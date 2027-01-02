# Graph retrieval and recovery checks

Run these tests on a dedicated Linux test worker with a local Docker
daemon, Go 1.27.5 and access to the pinned Go module. The application,
its database and its users are never inputs. The harness creates a new
container with synthetic documents, two organizations and two readers.
It opens only loopback ports and deletes each container after its test.
One test deliberately stops the server process inside its own container.

## Run the suite

Run `make test-graph-fixture` to verify image selection, port parsing
and interrupted setup cleanup on a build worker. CI also compiles
and vets the full suite. These checks need no running server.

Choose the exact Geode image that was reviewed for the release.
Verify the image digest and record the corresponding source revision
with the build. The binary needs the retrieval, traversal and
change-stream features from the SONNY-738 integration.

From the repository root, pass the full local image ID. For example,
if `REVIEWED_GEODE` already identifies that build in Docker, run

```bash
export GEODE_TEST_IMAGE_ID="$(docker image inspect --format '{{.Id}}' "$REVIEWED_GEODE")"
make test-graph-retrieval
```

The command refuses a missing or abbreviated ID. It never pulls a
server image. Do not point the Docker client at a remote daemon.
The tests use an ephemeral local certificate with verification disabled
inside the disposable fixture. They do not qualify production TLS.
Keep the server version, image ID, module checksum, test log and
exit status together as evidence. Never attach container environment
variables, SQL logs or database contents.

## Interpret the result

Each transport runs the same assertions with the real Go driver.

- Compare a text match and a nearest neighbor to the exact document
  visible to each reader. The two organizations share a graph and the
  same search inputs. A result from the other organization fails the run.
- Confirm that a read-only connection refuses a write. Reject a query
  with the wrong dimension or metric. Verify that a cancelled request
  leaves the connection usable.
- Rebuild the vector index and check both organizations on the new
  generation. Roll back and verify the original generation and hits.
- Exclude the cheaper, unrelated shortcut from the weighted path.
  Check the cost, document order and edge identifiers. A query over
  its cost budget has no path. Time and visit limits, and cancelling a running traversal, must return an
  error without partial rows.
- Interleave changes from both organizations. Save and repeat the
  first checkpoint. After a normal restart and, separately, process
  loss, verify saved positions, pending events, tenant membership
  and source counts. Confirm that the next acknowledgment drains
  the remaining events in that scope.

The discovery check records three unavailable federation guarantees.
If the engine starts advertising any of them, this suite requires a
new distributed qualification before its expectations can change.
A single-server pass gives no evidence for a multi-shard release.
Separate language bindings and model evaluation need their own runs.

## Qualification on December 30, 2026

[Review the harness](https://gitlab.devnw.com/geode/geode-test-harness/-/merge_requests/1)
and the exact build inputs before reusing this run.

| Input | Value |
| --- | --- |
| Geode source | `71bf1a145b67ef92b008e54f9f72db53498fc2de` |
| Local image | `sha256:3d80ffbed2eef6baa974b4f10942a9103d95d4da3f5892a8e7f65de766f17e0d` |
| Go | Linux amd64, 1.27.5, race detector enabled |
| Client | `geodedb.com/geode v0.2.5` |
| Module checksum | `h1:38i3SJlflarCxEKC0mjPvyMkB97cdRyNCNIWzpZMH8I=` |

The package passed in 74.836 seconds. Go reported 36 passes, counting
parent tests and subtests, with no skips. The two transports each
completed every check above. This image came from a local integration
build. Run the suite again on the release candidate before promotion.
