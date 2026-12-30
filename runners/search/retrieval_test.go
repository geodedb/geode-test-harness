//go:build geodesearch

package search_test

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"testing"

	"geodedb.com/geode"
)

// Identical text and query vectors appear in both accounts. The reference
// answer is the matching document in this reader's graph and tenant.
func compareHits(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	want := one(t, db, "MATCH (n:Doc {position:1}) RETURN id(n)")
	var text, vector int64
	var score float64
	{
		rows, err := db.QueryContext(t.Context(), "CALL geode.fts.search($indexName,$words,$hitCount)", sql.Named("indexName", "words"), sql.Named("words", "lark"), sql.Named("hitCount", int64(6)))
		if err != nil {
			t.Fatalf("BM25: %s", safeErr(err))
		}
		defer closeFixture(t, rows)
		if !rows.Next() || rows.Scan(&text, &score) != nil || !(score > 0) || math.IsInf(score, 0) || rows.Next() || rows.Err() != nil {
			t.Fatal("expected exactly one scored text hit")
		}
	}
	{
		rows, err := db.QueryContext(t.Context(), "MATCH (n:Doc) WHERE id(n) IN knn('emb',vectorf32([1.0,0.0]),1,'l2') RETURN id(n)")
		if err != nil {
			t.Fatalf("nearest vector: %s", safeErr(err))
		}
		defer closeFixture(t, rows)
		if !rows.Next() || rows.Scan(&vector) != nil || rows.Next() || rows.Err() != nil {
			t.Fatal("expected exactly one vector hit")
		}
	}
	if text != want || vector != want {
		t.Fatal("fusion inputs disagree with the visible document")
	}
	return want
}

// A failing statement must return no partial row and a server status.
// Connection failures never count as a successful refusal.
func refusal(t *testing.T, db *sql.DB, code, query string, args ...any) {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), query, args...)
	if err == nil {
		defer closeFixture(t, rows)
		if rows.Next() {
			t.Fatal("expected refusal without a result")
		}
		err = rows.Err()
	}
	var failure *geode.DriverError
	if !errors.As(err, &failure) || failure.Code != code {
		t.Fatalf("expected status %s, got %s", code, safeErr(err))
	}
	t.Logf("statement rejected with %s", failure.Code)
}

func search(t *testing.T, s *server) {
	n, m := s.documents(t)
	t.Run("FusionInputs", func(t *testing.T) {
		if compareHits(t, n.reader) == compareHits(t, m.reader) {
			t.Fatal("tenant fixtures did not have distinct document IDs")
		}
	})
	t.Run("ReadOnly", func(t *testing.T) {
		if _, err := n.reader.ExecContext(t.Context(), "CREATE (:Doc {position:4})"); !errors.Is(err, geode.ErrReadOnly) {
			t.Fatalf("expected client read-only refusal, got %s", safeErr(err))
		}
		if one(t, n.reader, "MATCH (n:Doc) RETURN count(n)") != 3 {
			t.Fatal("read-only fixture changed")
		}
	})
	t.Run("Dimension", func(t *testing.T) {
		refusal(t, n.reader, "22000", "MATCH (n:Doc) WHERE id(n) IN knn('emb',vectorf32([1.0,0.0,0.0]),1,'l2') RETURN id(n)")
	})
	t.Run("Metric", func(t *testing.T) {
		refusal(t, n.reader, "42704", "MATCH (n:Doc) WHERE id(n) IN knn('emb',vectorf32([1.0,0.0]),1,'cosine') RETURN id(n)")
	})
	t.Run("Cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		err := n.reader.QueryRowContext(ctx, "MATCH (n:Doc) RETURN count(n)").Scan(new(int64))
		if !errors.Is(err, context.Canceled) {
			t.Fatal("cancelled client request was not stopped")
		}
		compareHits(t, n.reader)
	})
	t.Run("RebuildAndRollback", func(t *testing.T) {
		const version = "CALL geode.retrieval.coverage('Doc','emb') YIELD generation"
		original := one(t, n.reader, version)
		if original <= 0 || one(t, m.reader, version) != original {
			t.Fatal("expected both scopes to see the initial generation")
		}
		write(t, n.writer, "CALL geode.vector.rebuild('vectors')")
		if next := one(t, n.reader, version); next <= original || one(t, m.reader, version) != next {
			t.Fatal("new generation not promoted consistently")
		}
		compareHits(t, n.reader)
		compareHits(t, m.reader)
		write(t, n.writer, "CALL geode.vector.rollback('vectors')")
		if one(t, n.reader, version) != original || one(t, m.reader, version) != original {
			t.Fatal("previous generation not restored")
		}
		compareHits(t, n.reader)
		compareHits(t, m.reader)
	})
}
