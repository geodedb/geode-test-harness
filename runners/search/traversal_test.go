//go:build geodesearch

package search_test

import (
	"database/sql"
	"errors"
	"reflect"
	"testing"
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
	t.Run("CancelNoPartialRows", func(t *testing.T) {
		refusal(t, n.reader, "58000", "CALL algo.bfs.stream($src,{"+options+",maxTimeMs:0})", from)
	})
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
