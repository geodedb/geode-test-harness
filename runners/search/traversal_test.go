//go:build geodesearch

package search_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func boundedPaths(t *testing.T, s *server) {
	n, _ := s.documents(t)
	var src, mid, dst, left, right int64
	err := n.reader.QueryRowContext(t.Context(), `MATCH (a:Doc)-[i:IMPORTS]->(b:Doc)-[j:CALLS]->(c:Doc)
   RETURN id(a),id(b),id(c),id(i),id(j)`).Scan(&src, &mid, &dst, &left, &right)
	if err != nil {
		t.Fatalf("reference path: %s", safeErr(err))
	}
	const options = "direction:'outgoing', relationshipTypes:['IMPORTS','CALLS'], maxDepth:2, maxNeighbors:1, provenance:'edges'"
	const weighted = "CALL algo.dijkstra.stream($src,$dst,{" + options + ",relationshipWeightProperty:'units',maxNodes:3,maxTimeMs:5000,maxCost:$budget})"
	from := sql.Named("src", src)
	to := sql.Named("dst", dst)
	t.Run("CostLimit", func(t *testing.T) {
		var nodes, edges any
		var cost float64
		err := n.reader.QueryRowContext(t.Context(), weighted, from, to, sql.Named("budget", int64(4))).Scan(&nodes, &cost, &edges)
		if !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("over-budget path must be absent: %s", safeErr(err))
		}
	})
	t.Run("TimeBudgetNoPartialRows", func(t *testing.T) {
		refusal(t, n.reader, "58000", "CALL algo.bfs.stream($src,{"+options+",maxTimeMs:0})", from)
	})
	t.Run("CancelNoPartialRows", func(t *testing.T) { cancelInFlight(t, s, n) })
	t.Run("VisitLimit", func(t *testing.T) {
		refusal(t, n.reader, "58000", "CALL algo.bfs.stream($src,{"+options+",maxNodes:1})", from)
	})
	t.Run("ExactCostAndProvenance", func(t *testing.T) {
		rows, err := n.reader.QueryContext(t.Context(), weighted, from, to, sql.Named("budget", int64(5)))
		if err != nil {
			t.Fatalf("weighted traversal: %s", safeErr(err))
		}
		defer closeFixture(t, rows)
		if !rows.Next() {
			t.Fatalf("no route: %s", safeErr(rows.Err()))
		}
		var nodes, edges any
		var cost float64
		if err := rows.Scan(&nodes, &cost, &edges); err != nil {
			t.Fatalf("read path: %s", safeErr(err))
		}
		if cost != 5 || !reflect.DeepEqual(nodes, []any{src, mid, dst}) || !reflect.DeepEqual(edges, []any{left, right}) {
			t.Fatalf("incorrect path, cost or provenance, received %T and %T", nodes, edges)
		}
		if rows.Next() || rows.Err() != nil {
			t.Fatal("expected one complete route")
		}
	})
}

// Eight hops through a clique of 12 are some 200 million walks, minutes of
// work, so the traversal is still running when its context is cancelled.
func cancelInFlight(t *testing.T, s *server, n *scope) {
	const members = 12
	for k := range members {
		write(t, n.writer, fmt.Sprintf("CREATE (:Busy {k:%d})", k))
	}
	write(t, n.writer, "MATCH (a:Busy), (b:Busy) WHERE a.k <> b.k CREATE (a)-[:NEXT]->(b)")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	const after = time.Second
	timer := time.AfterFunc(after, cancel)
	defer timer.Stop()
	start := time.Now()
	rows, err := n.reader.QueryContext(ctx, "MATCH (a:Busy {k:0})"+strings.Repeat("-[:NEXT]->()", 7)+"-[:NEXT]->(b) RETURN count(b)")
	got := 0
	if err == nil {
		defer closeFixture(t, rows)
		for rows.Next() {
			got++
		}
		err = rows.Err()
	}
	elapsed := time.Since(start)
	t.Logf("traversal ended after %s with %s and %d rows", elapsed.Round(time.Millisecond), safeErr(err), got)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation of a running traversal, got %s", safeErr(err))
	}
	if got != 0 {
		t.Fatalf("cancelled traversal returned %d partial rows", got)
	}
	if elapsed < after || elapsed > after+10*time.Second {
		t.Fatalf("cancellation at %s took effect after %s", after, elapsed)
	}
	if one(t, n.reader, "MATCH (n:Doc) RETURN count(n)") != 3 {
		t.Fatal("connection unusable after cancellation")
	}
}
