package badger_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	badgerdb "github.com/dgraph-io/badger/v4"

	"github.com/ckumar392/zonegit/pkg/store"
	badgerstore "github.com/ckumar392/zonegit/pkg/store/badger"
)

// A repo left by a process that died before flushing its memtable must still
// open. Its write-ahead log was filled under Badger's default memtable size
// and is replayed into a memtable sized by our options on open, so those
// options must not be smaller than the default.
func TestOpen_ReplaysWALFromDefaultOptions(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	db, err := badgerdb.Open(badgerdb.DefaultOptions(src).WithLogger(nil))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	// Same layout the store writes: "o/" + hash -> kind\x00payload.
	val := append([]byte("blob\x00"), make([]byte, 300<<10)...)
	const n = 120 // ~36MB: fits the default memtable, so it stays in the WAL
	for i := range n {
		h := sha256.Sum256(fmt.Appendf(nil, "obj-%d", i))
		key := append([]byte("o/"), h[:]...)
		if err := db.Update(func(txn *badgerdb.Txn) error { return txn.Set(key, val) }); err != nil {
			t.Fatal(err)
		}
	}

	// Copy the files while the source is still open: the same on-disk state
	// a crash leaves behind, with the memtable never flushed.
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() == "LOCK" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, e.Name()), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	s, err := badgerstore.Open(dst)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	var objects int
	if err := s.IterObjects(context.Background(), func(store.Hash, store.Object) error {
		objects++
		return nil
	}); err != nil {
		t.Fatalf("IterObjects: %v", err)
	}
	if objects != n {
		t.Fatalf("objects after replay: got %d, want %d", objects, n)
	}
}
