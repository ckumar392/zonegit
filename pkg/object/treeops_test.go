package object

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"testing"

	"github.com/ckumar392/zonegit/pkg/store"
	"github.com/ckumar392/zonegit/pkg/store/memstore"
)

// I4 (NotFound): walking a missing path returns store.ErrNotFound.
func TestInvariant_WalkMissingPath(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := memstore.New()

	// Build: root -> "api" -> {A: leaf}
	leaf := DecodeBlob([]byte("rrset"))
	leafHash, leafObj := leaf.Encode()
	if err := s.PutObject(ctx, leafHash, leafObj); err != nil {
		t.Fatal(err)
	}

	apiTree := Tree{Entries: []TreeEntry{
		{Kind: EntryLeaf, Name: "A", Hash: leafHash},
	}}
	apiHash, err := PutTree(ctx, s, apiTree)
	if err != nil {
		t.Fatal(err)
	}

	root := Tree{Entries: []TreeEntry{
		{Kind: EntrySubtree, Name: "api", Hash: apiHash},
	}}
	rootHash, err := PutTree(ctx, s, root)
	if err != nil {
		t.Fatal(err)
	}

	// Existing: root/api A -> found.
	if got, err := WalkTree(ctx, s, rootHash, []string{"api"}, "A"); err != nil || got != leafHash {
		t.Errorf("walk existing: %v %v", got, err)
	}

	// Missing label.
	_, err = WalkTree(ctx, s, rootHash, []string{"missing"}, "A")
	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("missing label: want ErrNotFound, got %v", err)
	}

	// Missing leaf.
	_, err = WalkTree(ctx, s, rootHash, []string{"api"}, "AAAA")
	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("missing leaf: want ErrNotFound, got %v", err)
	}
}

// UpdateTree adds a leaf to a fresh (zero-root) tree, creating any missing
// intermediates, and the resulting root resolves the leaf via WalkTree.
func TestUpdateTree_FromEmpty(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := memstore.New()

	leaf := DecodeBlob([]byte("the rrset"))
	leafHash, leafObj := leaf.Encode()
	if err := s.PutObject(ctx, leafHash, leafObj); err != nil {
		t.Fatal(err)
	}

	root, err := UpdateTree(ctx, s, store.ZeroHash, []string{"internal", "db"}, "A", leafHash)
	if err != nil {
		t.Fatalf("UpdateTree: %v", err)
	}
	if root.IsZero() {
		t.Fatal("expected non-zero root")
	}

	got, err := WalkTree(ctx, s, root, []string{"internal", "db"}, "A")
	if err != nil {
		t.Fatalf("walk after update: %v", err)
	}
	if got != leafHash {
		t.Fatalf("walk hash: got %s want %s", got.Short(), leafHash.Short())
	}
}

// Updating a leaf produces a new root, but unchanged sibling subtrees are
// reused by hash (structural sharing — the property that makes commits cheap).
func TestUpdateTree_StructuralSharing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := memstore.New()

	leafA := DecodeBlob([]byte("v1"))
	hA, oA := leafA.Encode()
	if err := s.PutObject(ctx, hA, oA); err != nil {
		t.Fatal(err)
	}
	leafB := DecodeBlob([]byte("static"))
	hB, oB := leafB.Encode()
	if err := s.PutObject(ctx, hB, oB); err != nil {
		t.Fatal(err)
	}

	// Build root with two siblings: api/A and stable/A.
	r1, err := UpdateTree(ctx, s, store.ZeroHash, []string{"api"}, "A", hA)
	if err != nil {
		t.Fatal(err)
	}
	r1, err = UpdateTree(ctx, s, r1, []string{"stable"}, "A", hB)
	if err != nil {
		t.Fatal(err)
	}

	// Capture the unchanged sibling subtree's hash.
	r1Tree, err := LoadTree(ctx, s, r1)
	if err != nil {
		t.Fatal(err)
	}
	stableEntry, ok := r1Tree.Get(EntrySubtree, "stable")
	if !ok {
		t.Fatal("stable subtree missing")
	}
	stableHashBefore := stableEntry.Hash

	// Change api/A to a new value.
	leafA2 := DecodeBlob([]byte("v2"))
	hA2, oA2 := leafA2.Encode()
	if err := s.PutObject(ctx, hA2, oA2); err != nil {
		t.Fatal(err)
	}
	r2, err := UpdateTree(ctx, s, r1, []string{"api"}, "A", hA2)
	if err != nil {
		t.Fatal(err)
	}
	if r2 == r1 {
		t.Fatal("changing a leaf must produce a new root hash")
	}

	r2Tree, err := LoadTree(ctx, s, r2)
	if err != nil {
		t.Fatal(err)
	}
	stableEntry2, ok := r2Tree.Get(EntrySubtree, "stable")
	if !ok {
		t.Fatal("stable subtree missing in r2")
	}
	if stableEntry2.Hash != stableHashBefore {
		t.Fatal("unchanged sibling subtree hash must be preserved (structural sharing)")
	}
}

// Setting a leaf to ZeroHash deletes it; deleting the last leaf prunes the
// subtree all the way up — but the zone root is allowed to be empty.
func TestUpdateTree_Delete(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := memstore.New()

	leaf := DecodeBlob([]byte("doomed"))
	h, o := leaf.Encode()
	if err := s.PutObject(ctx, h, o); err != nil {
		t.Fatal(err)
	}

	r, err := UpdateTree(ctx, s, store.ZeroHash, []string{"internal", "db"}, "A", h)
	if err != nil {
		t.Fatal(err)
	}

	// Walk should find it.
	if _, err := WalkTree(ctx, s, r, []string{"internal", "db"}, "A"); err != nil {
		t.Fatal(err)
	}

	// Delete the leaf.
	r2, err := UpdateTree(ctx, s, r, []string{"internal", "db"}, "A", store.ZeroHash)
	if err != nil {
		t.Fatal(err)
	}
	// internal/db should be pruned (empty); internal should also be pruned.
	// The root tree should have no "internal" subtree.
	rootTree, err := LoadTree(ctx, s, r2)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := rootTree.Get(EntrySubtree, "internal"); ok {
		t.Fatal("expected 'internal' to be pruned after deleting its only leaf")
	}
}

// UpdateTreeBatch must produce the same root as applying the same updates
// one by one with UpdateTree: adds, overwrites, deletes, deep paths, deletes
// that prune subtrees, and repeated keys where the last update wins.
func TestUpdateTreeBatch_MatchesSequential(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	labels := []string{"a", "b", "c", "www", "api"}
	types := []string{"A", "AAAA", "TXT"}
	randPath := func(rng *rand.Rand) []string {
		p := make([]string, rng.Intn(4))
		for i := range p {
			p[i] = labels[rng.Intn(len(labels))]
		}
		return p
	}

	for seed := int64(1); seed <= 50; seed++ {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			t.Parallel()
			rng := rand.New(rand.NewSource(seed))
			s := memstore.New()

			leaves := make([]store.Hash, 8)
			for i := range leaves {
				h, obj := DecodeBlob([]byte(fmt.Sprintf("rrset-%d", i))).Encode()
				if err := s.PutObject(ctx, h, obj); err != nil {
					t.Fatal(err)
				}
				leaves[i] = h
			}
			pick := func() store.Hash {
				if rng.Intn(3) == 0 {
					return store.ZeroHash
				}
				return leaves[rng.Intn(len(leaves))]
			}

			root := store.ZeroHash
			if seed%5 != 0 {
				var err error
				for range 30 {
					if root, err = UpdateTree(ctx, s, root, randPath(rng), types[rng.Intn(len(types))], leaves[rng.Intn(len(leaves))]); err != nil {
						t.Fatal(err)
					}
				}
			}

			updates := make([]LeafUpdate, 1+rng.Intn(40))
			for i := range updates {
				updates[i] = LeafUpdate{Path: randPath(rng), RRType: types[rng.Intn(len(types))], Leaf: pick()}
			}

			want := root
			for _, u := range updates {
				var err error
				if want, err = UpdateTree(ctx, s, want, u.Path, u.RRType, u.Leaf); err != nil {
					t.Fatal(err)
				}
			}
			got, err := UpdateTreeBatch(ctx, s, root, updates)
			if err != nil {
				t.Fatalf("UpdateTreeBatch: %v", err)
			}
			if got != want {
				t.Fatalf("root: got %s, want %s", got.Short(), want.Short())
			}
		})
	}
}

func TestUpdateTreeBatch_NoUpdatesKeepsRoot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := memstore.New()
	h, obj := DecodeBlob([]byte("rrset")).Encode()
	if err := s.PutObject(ctx, h, obj); err != nil {
		t.Fatal(err)
	}
	nonEmpty, err := UpdateTree(ctx, s, store.ZeroHash, []string{"www"}, "A", h)
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range []store.Hash{store.ZeroHash, nonEmpty} {
		got, err := UpdateTreeBatch(ctx, s, root, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got != root {
			t.Fatalf("got %s, want %s", got.Short(), root.Short())
		}
	}
}
