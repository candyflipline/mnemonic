package push

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/candyflipline/mnemonic/internal/wire"
)

type maskSecret struct{}

func (maskSecret) AppendLine(dst, line []byte) []byte {
	return append(dst, bytes.ReplaceAll(line, []byte("secret"), []byte("[x]"))...)
}

func TestHoldsOnlyAFileStoredWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(path, []byte("a secret\nb\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	whole := wire.Source{Size: 8, RawEnd: 11, HeadHash: wire.HeadHash([]byte("a [x]\n")), UpdatedMs: time.Now().UnixMilli() + 1}
	behind, other, legacy, stale := whole, whole, whole, whole
	stale.UpdatedMs -= 60_000
	behind.Size, behind.RawEnd = 6, 9
	other.HeadHash = wire.HeadHash([]byte("c\n"))
	legacy.RawEnd = 0
	for name, c := range map[string]struct {
		entry *wire.Source
		want  bool
	}{"whole": {&whole, true}, "behind": {&behind, false}, "other content": {&other, false}, "raw end unknown": {&legacy, false}, "absent": {nil, false}, "changed since the server took it": {&stale, false}} {
		if got := holds(c.entry, path, maskSecret{}); got != c.want {
			t.Errorf("%s: holds = %v, want %v", name, got, c.want)
		}
	}
	if err := os.WriteFile(path, []byte("a secret\nb\nc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if holds(&whole, path, maskSecret{}) {
		t.Error("a file with a line still being written is held")
	}
}
