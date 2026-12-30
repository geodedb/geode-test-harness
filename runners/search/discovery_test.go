//go:build geodesearch

package search_test

import "testing"

func discovery(t *testing.T, s *server) {
	c := s.connector(t, "", "", "geode", s.phrase)
	defer closeFixture(t, c)
	info, err := c.ServerInfo(t.Context())
	if err != nil {
		t.Fatalf("read capabilities: %s", safeErr(err))
	}
	t.Logf("server version %s", info.Version)
	for _, feature := range []string{"retrieval_ready", "fts_search", "weighted_path_raw_property", "cdc_ordered_resumable", "cdc_tenant_bound"} {
		if !info.Capabilities.Has(feature) {
			t.Errorf("%s unavailable", feature)
		}
	}
	for _, feature := range []string{"federation_authorization_preserved", "federation_deterministic_topk", "federation_partial_shard_errors"} {
		if available, ok := info.Capabilities[feature]; !ok || available {
			t.Errorf("%s needs an explicit multi-shard qualification run", feature)
			continue
		}
		t.Logf("%s disabled, distributed qualification outstanding", feature)
	}
}
