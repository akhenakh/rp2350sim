package devices

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

func TestBuildFAT32FromDir(t *testing.T) {
	src := t.TempDir()
	writeTestFile(t, src, "hello world.txt", []byte("hello fat32\n"))
	writeTestFile(t, src, "EMPTY.TXT", nil)
	writeTestFile(t, src, "sub/notes.md", []byte("# notes\n"))
	writeTestFile(t, src, "sub/deeper/data.bin", []byte{0, 1, 2, 3, 0xFE, 0xFF})

	img, manifest, err := BuildFAT32FromDir(src, 40<<20)
	if err != nil {
		t.Fatal(err)
	}
	l, err := parseFAT32(img)
	if err != nil {
		t.Fatal(err)
	}
	if l.sectorSize != 512 || l.rootCluster != 2 {
		t.Fatalf("layout = %+v", l)
	}
	root, err := readDirEntries32(img, l, l.rootCluster)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]fatDirEntry{}
	for _, e := range root {
		byName[e.name] = e
	}
	hello, ok := byName["hello world.txt"]
	if !ok {
		t.Fatalf("long name missing from root: %+v", root)
	}
	data, err := readClusterChain32(img, l, hello.cluster, hello.size)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hello fat32\n" {
		t.Fatalf("hello = %q", data)
	}
	sub, ok := byName["sub"]
	if !ok || sub.attr&fatAttrDirectory == 0 {
		t.Fatalf("subdirectory missing: %+v", root)
	}
	subEntries, err := readDirEntries32(img, l, sub.cluster)
	if err != nil {
		t.Fatal(err)
	}
	subNames := map[string]fatDirEntry{}
	for _, e := range subEntries {
		subNames[e.name] = e
	}
	if _, ok := subNames["notes.md"]; !ok {
		t.Fatalf("notes.md missing from sub: %+v", subEntries)
	}
	if _, ok := subNames["deeper"]; !ok {
		t.Fatalf("deeper missing from sub: %+v", subEntries)
	}
	for _, p := range []string{"hello world.txt", "EMPTY.TXT", "sub", "sub/notes.md", "sub/deeper", "sub/deeper/data.bin"} {
		if !manifest[p] {
			t.Errorf("manifest lacks %q: %v", p, manifest)
		}
	}
	if _, err := exec.LookPath("fsck.fat"); err == nil {
		path := filepath.Join(t.TempDir(), "card.img")
		if err := os.WriteFile(path, img, 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("fsck.fat", "-n", path).CombinedOutput(); err != nil {
			t.Fatalf("fsck.fat: %v\n%s", err, out)
		}
	}
}

func TestSyncFAT32ToDir(t *testing.T) {
	src := t.TempDir()
	writeTestFile(t, src, "a.txt", []byte("A"))
	writeTestFile(t, src, "sub/b.txt", []byte("B"))
	img, manifest, err := BuildFAT32FromDir(src, 40<<20)
	if err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	writeTestFile(t, dst, "keep.me", []byte("host file"))
	card, err := NewSDCard(rp2350.New(), -1, "", dst, "")
	if err != nil {
		t.Fatal(err)
	}
	card.image = img
	card.manifest = manifest
	if err := card.Sync(); err != nil {
		t.Fatal(err)
	}
	got := dirSnapshot(t, dst)
	if got["a.txt"] != "A" || got["sub/b.txt"] != "B" {
		t.Fatalf("sync did not write files: %v", got)
	}
	if got["keep.me"] != "host file" {
		t.Fatal("unrelated host file disappeared")
	}

	// Removing a file from the image removes it on the host after sync.
	src2 := t.TempDir()
	writeTestFile(t, src2, "c.txt", []byte("C"))
	img2, _, err := BuildFAT32FromDir(src2, 40<<20)
	if err != nil {
		t.Fatal(err)
	}
	card.image = img2
	if err := card.Sync(); err != nil {
		t.Fatal(err)
	}
	got = dirSnapshot(t, dst)
	if _, ok := got["a.txt"]; ok {
		t.Fatal("deleted a.txt stayed on the host")
	}
	if got["c.txt"] != "C" {
		t.Fatalf("c.txt missing: %v", got)
	}
}
