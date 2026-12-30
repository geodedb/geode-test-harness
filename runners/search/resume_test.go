//go:build geodesearch

package search_test

import (
	"database/sql"
	"errors"
	"fmt"
	"testing"
)

func subscribe(t *testing.T, a *scope) int64 {
	t.Helper()
	var tenant string
	var first int64
	if err := a.writer.QueryRowContext(t.Context(), "CALL cdc.subscribe()").Scan(&tenant, &first); err != nil || tenant != a.name || first <= 0 {
		t.Fatalf("get tenant cursor: %s", safeErr(err))
	}
	return first
}

// Strictly generated numbers only. CDC parameters in these procedures are
// integer literals, unlike the typed parameters accepted by search.
func events(t *testing.T, a *scope, from int64, want []int64) int64 {
	t.Helper()
	rows, err := a.writer.QueryContext(t.Context(), fmt.Sprintf("CALL cdc.get_events(%d,10)", from))
	if err != nil {
		t.Fatalf("read changes: %s", safeErr(err))
	}
	defer closeFixture(t, rows)
	last := from - 1
	for _, id := range want {
		if !rows.Next() {
			t.Fatalf("change missing: %s", safeErr(rows.Err()))
		}
		var seq, entityID, ts int64
		var tenant, whichGraph, change, kind string
		if err := rows.Scan(&seq, &tenant, &whichGraph, &change, &kind, &entityID, &ts); err != nil {
			t.Fatalf("scan event: %s", safeErr(err))
		}
		if seq <= last || tenant != a.name || whichGraph != graph || id != entityID || ts <= 0 {
			t.Fatal("unexpected event, sequence or scope")
		}
		last = seq
	}
	if rows.Next() || rows.Err() != nil {
		t.Fatal("unexpected trailing event or read failure")
	}
	return last
}

func checkpoint(t *testing.T, a *scope, query string, want int64) int64 {
	t.Helper()
	var name string
	var seq, stamp int64
	err := a.writer.QueryRowContext(t.Context(), query).Scan(&name, &seq, &stamp)
	if want == 0 && errors.Is(err, sql.ErrNoRows) {
		return 0
	}
	if err != nil || seq != want || name != "projection" || stamp <= 0 {
		t.Fatalf("unexpected checkpoint: %s", safeErr(err))
	}
	return stamp
}

func resume(t *testing.T, s *server)      { replay(t, s, false) }
func processLoss(t *testing.T, s *server) { replay(t, s, true) }
func replay(t *testing.T, s *server, abrupt bool) {
	admin := s.connect(t, "", "", "geode", s.phrase)
	n := s.create(t, admin, "north")
	m := s.create(t, admin, "south")
	startNorth, startSouth := subscribe(t, n), subscribe(t, m)
	write(t, n.writer, "CREATE (:Event {position:1})")
	write(t, m.writer, "CREATE (:Event {position:2})")
	write(t, n.writer, "CREATE (:Event {position:3})")
	first := one(t, n.reader, "MATCH (e:Event {position:1}) RETURN id(e)")
	middle := one(t, m.reader, "MATCH (e:Event {position:2}) RETURN id(e)")
	last := one(t, n.reader, "MATCH (e:Event {position:3}) RETURN id(e)")
	offset := events(t, n, startNorth, []int64{first, last})
	south := events(t, m, startSouth, []int64{middle})
	if offset <= south {
		t.Fatal("source ordering lost")
	}
	// Acknowledge only the first event, then lose the process before
	// acknowledging the second. Re-delivery after restart is mandatory.
	const read = "CALL cdc.get_checkpoint('projection')"
	ack := fmt.Sprintf("CALL cdc.checkpoint('projection',%d)", startNorth)
	stamp := checkpoint(t, n, ack, startNorth)
	if checkpoint(t, n, ack, startNorth) != stamp {
		t.Fatal("repeated checkpoint changed its receipt")
	}
	checkpoint(t, m, read, 0)
	if abrupt {
		docker(t, nil, "kill", "--signal=KILL", s.id)
	} else {
		docker(t, nil, "stop", "--time=20", s.id)
	}
	s.start(t)
	for _, a := range []*scope{n, m} {
		a.writer = s.connect(t, a.name, graph, "geode", s.phrase)
		a.reader = s.connect(t, a.name, graph, a.user, a.phrase)
	}
	if checkpoint(t, n, read, startNorth) != stamp {
		t.Fatal("receipt changed after restart")
	}
	checkpoint(t, m, read, 0)
	if events(t, n, startNorth+1, []int64{last}) != offset || events(t, m, startSouth, []int64{middle}) != south {
		t.Fatal("redo changed event positions")
	}
	if one(t, n.reader, "MATCH (e:Event) RETURN count(e)") != 2 || one(t, m.reader, "MATCH (e:Event) RETURN count(e)") != 1 {
		t.Fatal("unexpected counts after restart")
	}
	checkpoint(t, n, fmt.Sprintf("CALL cdc.checkpoint('projection',%d)", offset), offset)
	events(t, n, offset+1, nil)
}
