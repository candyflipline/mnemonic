package push

import (
	"bytes"
	"context"
	"os"

	"github.com/candyflipline/mnemonic/internal/config"
	"github.com/candyflipline/mnemonic/internal/wire"
)

// Held returns the paths whose every byte the server has on disk, by the state
// it sends at connect. A file that is empty, ends mid-line, cannot be read or
// changed after the server last took bytes of it is not held. The connect ends this machine's resident stream, which redials.
func Held(ctx context.Context, cfg config.Client, red Redactor, paths []string) ([]string, error) {
	u, err := dial(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := u.close(ctx); err != nil {
		return nil, err
	}
	var out []string
	for _, p := range paths {
		if holds(u.sources[wire.SrcID(p)], p, red) {
			out = append(out, p)
		}
	}
	return out, nil
}

func holds(entry *wire.Source, path string, red Redactor) bool {
	if entry == nil || entry.RawEnd == 0 {
		return false
	}
	// Lengths and the first line do not show a later line rewritten in place.
	fi, err := os.Stat(path)
	if err != nil || fi.ModTime().UnixMilli() > entry.UpdatedMs {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil || int64(len(raw)) != entry.RawEnd {
		return false
	}
	r := redactLines(red, raw, 0)
	if len(r.rawEnds) == 0 || r.rawEnds[len(r.rawEnds)-1] != entry.RawEnd {
		return false
	}
	return int64(len(r.body)) == entry.Size && wire.HeadHash(r.body[:bytes.IndexByte(r.body, '\n')+1]) == entry.HeadHash
}
