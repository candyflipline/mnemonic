package index

import (
	"iter"

	"github.com/candyflipline/mnemonic/internal/schema"
)

// antigravitySpans: a planner response's blocks share an item id as a
// pi-family message's do.
func antigravitySpans(harness, sid string, rows iter.Seq[*borrowedRow]) []schema.Span {
	return flatSpans("antigravity", piFamilyChatKey)(harness, sid, rows)
}
