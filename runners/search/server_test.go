//go:build geodesearch

package search_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"geodedb.com/geode"
)

// The suite never accepts a server address, an application identity, or a
// production configuration. It owns the entire lifetime of one local server.
type server struct {
	id, port, phrase string
	transport        geode.TransportType
}

func docker(t *testing.T, extra []string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Env = append(cmd.Environ(), extra...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("docker %s failed (%v)", args[0], err)
	}
	return strings.TrimSpace(string(out))
}

func launch(t *testing.T, transport geode.TransportType) *server {
	t.Helper()
	image := os.Getenv("GEODE_TEST_IMAGE_ID")
	if !imageID.MatchString(image) {
		t.Fatal("select a reviewed local image by full GEODE_TEST_IMAGE_ID")
	}
	s := &server{transport: transport, phrase: "Local graph fixture 7 " + rand.Text()}
	var key [32]byte
	rand.Read(key[:])
	env := []string{"GEODE_ADMIN_PASSWORD=" + s.phrase, fmt.Sprintf("GEODE_AUTH_HMAC_KEY=%x", key)}
	label := rand.Text()
	name := "search-check-" + strings.ToLower(label)
	// Docker may finish creating the fixture after a timed out CLI has
	// exited. Register cleanup first, and verify ownership on that path.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		id := s.id
		if id == "" {
			data, err := exec.CommandContext(ctx, "docker", "inspect", "--type=container", "-f", `{{.Id}} {{.Image}} {{index .Config.Labels "dev.lanning.search"}} {{.State.Status}}`, name).Output()
			if err != nil {
				t.Logf("could not confirm creation of fixture %s", name)
				return
			}
			id = interruptedFixture(string(data), image, label)
			if id == "" {
				t.Error("interrupted fixture did not match the expected container")
				return
			}
		}
		if err := exec.CommandContext(ctx, "docker", "rm", "--force", "--volumes", id).Run(); err != nil {
			t.Errorf("cleanup failed for %s", name)
		}
	})
	s.id = docker(t, env, "create", "--pull=never", "--name", name, "--label", "dev.lanning.search="+label,
		"--no-healthcheck", "--cap-drop=ALL", "--security-opt=no-new-privileges",
		"--pids-limit=1024", "--cpus=2", "-p", "127.0.0.1::3141/udp", "-p", "127.0.0.1::50051/tcp", "-e", "GRPC_ZIG_BIND_ADDR=0.0.0.0",
		"-e", "GEODE_ADMIN_PASSWORD", "-e", "GEODE_AUTH_HMAC_KEY",
		"-e", "GEODE_ALLOW_INSECURE_TLS=1", "-e", "GEODE_STRICT_TENANCY=1", "-e", "GEODE_CDC_ENABLE=1",
		image, "serve", "--listen", "0.0.0.0:3141", "--listen-grpc", "0.0.0.0:50051", "--data-dir", "/data", "--log-level", "error")
	if got := docker(t, nil, "inspect", "-f", "{{.Image}}", s.id); got != image {
		t.Fatal("server image mismatch")
	}
	t.Logf("isolated Geode %s, strict tenancy, capture enabled", image)
	s.start(t)
	return s
}

func (s *server) start(t *testing.T) {
	t.Helper()
	docker(t, nil, "start", s.id)
	endpoint := "3141/udp"
	if s.transport == geode.TransportGRPC {
		endpoint = "50051/tcp"
	}
	port, ok := localPort(docker(t, nil, "port", s.id, endpoint))
	if !ok {
		t.Fatal("fixture needs a loopback mapping")
	}
	s.port = port
	for range 50 {
		if docker(t, nil, "inspect", "-f", "{{.State.Running}}", s.id) != "true" {
			t.Fatal("fixture server exited")
		}
		if s.ready(t) {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("fixture server did not become ready")
}
func (s *server) connector(t *testing.T, tenant, graph, user, phrase string) *geode.Connector {
	t.Helper()
	c, err := geode.NewConnector(&geode.Config{
		Transport: s.transport, Host: "127.0.0.1", Port: s.port, Username: user, Password: phrase,
		Graph: graph, Tenant: tenant, StrictTenancy: tenant != "", ReadOnly: user != "geode",
		InsecureSkipVerify: true, // isolated container, loopback only
		ConnectTimeout:     2,
	})
	if err != nil {
		t.Fatal("invalid fixture connection settings")
	}
	return c
}

func (s *server) ready(t *testing.T) bool {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	db := sql.OpenDB(s.connector(t, "", "", "geode", s.phrase))
	defer closeFixture(t, db)
	var n int
	return db.QueryRowContext(ctx, "RETURN 1").Scan(&n) == nil && n == 1
}

func (s *server) connect(t *testing.T, tenant, graph, user, phrase string) *sql.DB {
	t.Helper()
	db := sql.OpenDB(s.connector(t, tenant, graph, user, phrase))
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error("close fixture database")
		}
	})
	db.SetMaxOpenConns(1)
	return db
}

func safeErr(err error) string {
	var e *geode.DriverError
	if errors.As(err, &e) {
		return fmt.Sprintf("%T (%s)", e, e.Code)
	}
	return fmt.Sprintf("%T", err)
}

func closeFixture(t *testing.T, resource io.Closer) {
	t.Helper()
	if err := resource.Close(); err != nil {
		t.Error("could not close local fixture resource")
	}
}

var imageID = regexp.MustCompile("^sha256:[0-9a-f]{64}$")

func localPort(address string) (string, bool) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" {
		return "", false
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return "", false
	}
	return port, true
}

func interruptedFixture(result, image, label string) string {
	f := strings.Fields(result)
	if len(f) != 4 || !imageID.MatchString("sha256:"+f[0]) || f[1] != image || f[2] != label || f[3] != "created" {
		return ""
	}
	return f[0]
}
