package repo_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/miekg/dns"

	"github.com/ckumar392/zonegit/pkg/object"
	"github.com/ckumar392/zonegit/pkg/repo"
	"github.com/ckumar392/zonegit/pkg/store"
	"github.com/ckumar392/zonegit/pkg/store/memstore"
)

type countingStore struct {
	*memstore.Store
	treePuts int
}

func (s *countingStore) PutObject(ctx context.Context, h store.Hash, o store.Object) error {
	if o.Kind == string(object.KindTree) {
		s.treePuts++
	}
	return s.Store.PutObject(ctx, h, o)
}

func stage(t *testing.T, r *repo.Repo, rrs []dns.RR) {
	t.Helper()
	for _, rr := range rrs {
		if err := r.Set(ctx(), []dns.RR{rr}); err != nil {
			t.Fatal(err)
		}
	}
}

// A commit must write each changed tree exactly once. Writing the root once
// per staged change leaves the intermediate roots in the store forever,
// unreachable, which is what fills disks under a steady change stream.
func TestCommit_WritesEachChangedTreeOnce(t *testing.T) {
	tests := []struct {
		name    string
		changes int
	}{
		{name: "single change", changes: 1},
		{name: "batch of 20", changes: 20},
		{name: "batch of 50", changes: 50},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := &countingStore{Store: memstore.New()}
			r, err := repo.Open(repo.Options{Storage: s})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = r.Close() })
			if err := r.Init(ctx(), "foo.com."); err != nil {
				t.Fatal(err)
			}
			ident := object.Identity{Name: "t", Email: "t@t"}

			base := make([]dns.RR, 0, 101)
			base = append(base, mustRR(t, "foo.com. 300 IN SOA ns1.foo.com. admin.foo.com. 1 3600 600 86400 300"))
			for i := range 100 {
				base = append(base, mustRR(t, fmt.Sprintf("h%d.foo.com. 300 IN A 192.0.2.1", i)))
			}
			stage(t, r, base)
			if _, err := r.Commit(ctx(), ident, "base"); err != nil {
				t.Fatal(err)
			}

			var batch []dns.RR
			for i := range tc.changes {
				batch = append(batch, mustRR(t, fmt.Sprintf("h%d.foo.com. 300 IN A 198.51.100.1", i)))
			}
			stage(t, r, batch)
			s.treePuts = 0
			if _, err := r.Commit(ctx(), ident, "batch"); err != nil {
				t.Fatal(err)
			}

			// One subtree per changed name, plus the root (which also
			// carries the auto-bumped apex SOA).
			if want := tc.changes + 1; s.treePuts != want {
				t.Fatalf("tree writes: got %d, want %d", s.treePuts, want)
			}
		})
	}
}
