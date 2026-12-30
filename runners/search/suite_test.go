//go:build geodesearch

package search_test

import (
	"strings"
	"testing"

	"geodedb.com/geode"
)

func TestGraphRetrieval(t *testing.T) {
	for _, transport := range []geode.TransportType{geode.TransportQUIC, geode.TransportGRPC} {
		t.Run(transport.String(), func(t *testing.T) {
			for _, step := range []struct {
				name  string
				check func(t *testing.T, s *server)
			}{
				{"Discovery", discovery},
				{"Isolation", isolation},
				{"Search", search},
				{"BoundedPaths", boundedPaths},
				{"Restart", resume},
				{"ProcessLoss", processLoss},
			} {
				t.Run(step.name, func(t *testing.T) { step.check(t, launch(t, transport)) })
			}
		})
	}
}

func TestFixtureSelection(t *testing.T) {
	id := strings.Repeat("1", 64)
	image := "sha256:" + strings.Repeat("a", 64)
	if !imageID.MatchString(image) {
		t.Fatal("full local image ID refused")
	}
	for _, bad := range []string{"latest", "", image[:12], "geode@" + image, "sha256:" + strings.Repeat("g", 64)} {
		if imageID.MatchString(bad) {
			t.Fatal("unqualified server image accepted")
		}
	}
	if p, ok := localPort("127.0.0.1:3141"); !ok || p != "3141" {
		t.Fatal("valid mapping refused")
	}
	for _, bad := range []string{"127.0.0.1", "0.0.0.0:3141", "127.0.0.1:65536", "127.0.0.1:0", "127.0.0.1:http", "127.0.0.1:3141\n127.0.0.1:3142"} {
		if _, ok := localPort(bad); ok {
			t.Fatal("invalid mapping accepted")
		}
	}
	row := id + " " + image + " example created"
	if interruptedFixture(row, image, "example") != id {
		t.Fatal("could not confirm created fixture")
	}
	for _, bad := range []string{"", row + " extra", strings.Replace(row, id, "partial", 1), strings.Replace(row, "example", "different", 1), strings.Replace(row, "created", "running", 1), strings.Replace(row, image, "other", 1)} {
		if interruptedFixture(bad, image, "example") != "" {
			t.Fatal("could not distinguish different container")
		}
	}
}
