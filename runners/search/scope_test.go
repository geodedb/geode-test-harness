//go:build geodesearch

package search_test

import (
	"crypto/rand"
	"database/sql"
	"testing"
)

const graph = "library"

type scope struct {
	name, user, phrase string
	writer, reader     *sql.DB
}

func write(t *testing.T, db *sql.DB, query string) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), query); err != nil {
		t.Fatalf("prepare fixture: %s", safeErr(err))
	}
}
func one(t *testing.T, db *sql.DB, query string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := db.QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("read number: %s", safeErr(err))
	}
	return n
}
func truth(t *testing.T, db *sql.DB, query string) {
	t.Helper()
	var ok bool
	if err := db.QueryRowContext(t.Context(), query).Scan(&ok); err != nil || !ok {
		t.Fatalf("could not provision fixture: %s", safeErr(err))
	}
}
func (s *server) create(t *testing.T, admin *sql.DB, name string) *scope {
	t.Helper()
	a := &scope{name: name, user: "view_" + name, phrase: "Local reader 8 " + rand.Text()}
	truth(t, admin, "CALL geode.tenant.create('"+a.name+"') YIELD created")
	a.writer = s.connect(t, name, graph, "geode", s.phrase)
	// Each reader has one tenant and read access to the shared test graph.
	write(t, admin, "CREATE USER "+a.user+" SET PASSWORD '"+a.phrase+"'")
	write(t, admin, "ALTER USER "+a.user+" SET ROLE readonly")
	write(t, admin, "GRANT READ ON GRAPH "+graph+" TO "+a.user)
	truth(t, admin, "CALL geode.tenant.grant('"+a.user+"','"+a.name+"') YIELD granted")
	a.reader = s.connect(t, name, graph, a.user, a.phrase)
	return a
}

func (s *server) documents(t *testing.T) (*scope, *scope) {
	t.Helper()
	admin := s.connect(t, "", "", "geode", s.phrase)
	n := s.create(t, admin, "north")
	m := s.create(t, admin, "south")
	write(t, n.writer, `INSERT (x:Doc {position:1, body:'lark nest', emb:vectorf32([1.0,0.0])}),
   (y:Doc {position:2, body:'flight', emb:vectorf32([0.0,1.0])}),
   (z:Doc {position:3, body:'song', emb:vectorf32([2.0,1.0])}),
   (x)-[:IMPORTS {units:2}]->(y), (y)-[:CALLS {units:3}]->(z),
   (x)-[:OTHER {units:0}]->(z)`)
	write(t, m.writer, "CREATE (:Doc {position:1, body:'lark marsh', emb:vectorf32([1.0,0.0])})")
	write(t, n.writer, "CREATE INDEX words FOR (n:Doc) ON (n.body) USING fulltext")
	write(t, n.writer, "CREATE INDEX vectors ON Doc (emb) USING vector WITH (metric = 'l2')")
	return n, m
}
func isolation(t *testing.T, s *server) {
	n, m := s.documents(t)
	const count = "MATCH (n:Doc) RETURN count(n)"
	if one(t, n.reader, count) != 3 || one(t, m.reader, count) != 1 {
		t.Fatal("unexpected tenant counts")
	}
}
