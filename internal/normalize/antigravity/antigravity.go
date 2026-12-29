// Package antigravity parses Antigravity's transcript_full.jsonl, one file per
// thread under brain/<thread uuid>/.
package antigravity

import (
	"fmt"
	"io"
	"strings"

	"github.com/candyflipline/mnemonic/internal/normalize"
	"github.com/candyflipline/mnemonic/internal/normalize/shared"
	"github.com/candyflipline/mnemonic/internal/schema"
)

const harness = "antigravity"

type Parser struct{}

func (Parser) Harness() string { return harness }

func (Parser) Version() int { return 1 }

func (Parser) Parse(r io.Reader, src normalize.SourceMeta, from normalize.State, emit func(*schema.Event) error) (normalize.State, error) {
	return shared.ParseJSONL(r, src, from, source{}, emit)
}

func init() { normalize.Register(Parser{}) }

type source struct{}

func (source) Harness() string                               { return harness }
func (source) DefaultInferenceProvider() string              { return harness }
func (source) Preflight(rec shared.JSON) (shared.JSON, bool) { return rec, true }
func (source) RecordTS(rec shared.JSON) string               { return shared.ToStr(shared.Get(rec, "created_at")) }
func (source) TopType(rec shared.JSON) string                { return shared.ToStr(shared.Get(rec, "type")) }

func (source) SourceMetadata(rec shared.JSON) shared.SourceMetadata {
	return shared.SourceMetadata{InferenceProvider: harness, ModelHintFallback: model(rec)}
}

func (source) Cwd(rec shared.JSON) string {
	calls, _ := shared.AsArray(shared.Get(rec, "tool_calls"))
	for _, call := range calls {
		if cwd, ok := shared.FirstString(shared.Get(call, "args"), "Cwd"); ok {
			return cwd
		}
	}
	return ""
}

// SessionID is the thread uuid after brain/. Every thread's file has the same
// name, so the file stem never identifies one.
func (source) SessionID(_ shared.JSON, sctx shared.SourceRecordContext) string {
	if i := strings.LastIndex(sctx.SourceFile, "/brain/"); i >= 0 {
		if id, _, ok := strings.Cut(sctx.SourceFile[i+len("/brain/"):], "/"); ok && id != "" {
			return id
		}
	}
	return harness + ":" + sctx.SourceFile
}

// stepID names a step of a thread. The result of a planner response's i-th
// tool call is the line at step_index+1+i; lines carry no call id of their own.
func stepID(sessionID string, step uint64) string {
	return fmt.Sprintf("%s:step-%d", sessionID, step)
}

func (source) Normalize(rec shared.JSON, ctx *shared.Ctx, topType, baseUID, modelHint string) *shared.Partials {
	em := shared.NewEmitter(ctx)
	step := shared.ToU64(shared.Get(rec, "step_index"))
	status := strings.ToLower(shared.ToStr(shared.Get(rec, "status")))
	content := shared.ToStr(shared.Get(rec, "content"))
	text := content
	if e := shared.ToStr(shared.Get(rec, "error")); e != "" && !strings.Contains(content, e) {
		text = strings.TrimPrefix(content+"\n"+e, "\n")
	}
	planner := topType == "PLANNER_RESPONSE"

	push := func(suffix, kind, payloadType, actor, contentType, body string, payload shared.JSON) *shared.EventRow {
		row := em.EventForJSON(em.Ctx.UID(baseUID, suffix), kind, payloadType, actor, body, payload)
		row.SetContentTypes([]string{contentType})
		row.Event.OpStatus = status
		// The item id is part of an event's identity, and keeps two steps
		// with the same text apart.
		row.Event.ItemID = stepID(ctx.SessionID, step)
		if planner {
			row.Event.Model = model(rec)
		}
		em.PushEvent(row)
		return row
	}

	if thinking := shared.ToStr(shared.Get(rec, "thinking")); thinking != "" {
		push("reasoning", "reasoning", "reasoning", "assistant", "reasoning", thinking,
			map[string]any{"thinking": thinking}).Event.HasReasoning = 1
	}

	rest := map[string]any{}
	for k, v := range shared.AsObjectOrEmpty(rec) {
		if k != "thinking" && k != "tool_calls" {
			rest[k] = v
		}
	}

	switch topType {
	case "PLANNER_RESPONSE":
		if text != "" {
			push("message", "message", "agent_message", "assistant", "text", text, rest)
		}
	case "GENERIC":
		pushResult(rec, em, push, stepID(ctx.SessionID, step), status, text, rest)
	case "USER_INPUT":
		request, context := splitUserInput(text)
		push("user", "message", "user_message", "user", "text", request,
			map[string]any{"content": request, "origin": map[string]any{"kind": "human"}})
		if context != "" {
			push("context", "system", "system", "system", "text", context, map[string]any{"content": context})
		}
	case "CHECKPOINT":
		push("checkpoint", "compacted_raw", "compacted", "system", "text", text, rest).Event.Model =
			shared.CanonicalizeModel(harness, modelHint)
	default:
		push("system", "system", "system", "system", "text", text, rest)
	}

	calls, _ := shared.AsArray(shared.Get(rec, "tool_calls"))
	for i, call := range calls {
		args := shared.Get(call, "args")
		name := shared.ToStr(shared.Get(call, "name"))
		id := stepID(ctx.SessionID, step+1+uint64(i))
		inputJSON := shared.Compact(args)
		row := push(fmt.Sprintf("call:%d", i), "tool_call", "tool_use", "assistant", "tool_use", inputJSON, call)
		em.PushToolRequest(row.Event.EventUID, id, "", name, inputJSON)
	}

	// A response still streaming is written again when it ends, so only the
	// ended line carries its usage.
	if (planner || topType == "CHECKPOINT") && status != "running" {
		if t, ok := usage(rec); ok {
			if len(em.Partials.Events) == 0 {
				push("usage", "message", "agent_message", "assistant", "text", "", rest)
			}
			em.Partials.Events[0].SetTokenAccounting(t)
		}
	}
	return &em.Partials
}

type pushFunc func(suffix, kind, payloadType, actor, contentType, body string, payload shared.JSON) *shared.EventRow

func pushResult(rec shared.JSON, em *shared.Emitter, push pushFunc, id, status, text string, payload shared.JSON) {
	failed := status == "error" || status == "invalid" || status == "canceled" ||
		shared.ToStr(shared.Get(rec, "error")) != ""
	if code := shared.ToStr(shared.Get(rec, "exit_code")); code != "" && code != "0" {
		failed = true
	}
	var toolError uint8
	if failed {
		toolError = 1
	}
	row := push("result", "tool_result", "tool_result", "tool", "tool_result", text, payload)
	em.PushToolResponse(row.Event.EventUID, id, "", "", toolError, "", shared.Compact(text), text)
}

// splitUserInput parts the person's request from the metadata Antigravity
// appends after it. Input without the wrapper is all request.
func splitUserInput(text string) (request, context string) {
	body, wrapped := strings.CutPrefix(text, "<USER_REQUEST>\n")
	end := strings.LastIndex(body, "\n</USER_REQUEST>")
	if !wrapped || end < 0 {
		return text, ""
	}
	return body[:end], strings.TrimSpace(body[end+len("\n</USER_REQUEST>"):])
}

func model(rec shared.JSON) string {
	return shared.CanonicalizeModel(harness, shared.ToStr(shared.Get(rec, "model")))
}

// usage reads a line's counts. input_tokens leaves out cache reads, which are
// counted beside it.
func usage(rec shared.JSON) (shared.TokenAccounting, bool) {
	in := shared.ToU64(shared.Get(rec, "input_tokens"))
	out := shared.ToU64(shared.Get(rec, "output_tokens"))
	cacheRead := shared.ToU64(shared.Get(rec, "cache_read_tokens"))
	if in == 0 && out == 0 && cacheRead == 0 {
		return shared.TokenAccounting{}, false
	}
	return shared.NewTokenAccounting("generation").
		WithBuckets(
			shared.BucketValue{Key: "input_text", Value: in},
			shared.BucketValue{Key: "output_text", Value: out},
			shared.BucketValue{Key: "input_cache_read", Value: cacheRead},
		).
		WithLegacyScalars(in, out, cacheRead, 0).
		WithRawUsage(map[string]any{
			"input_tokens": shared.Get(rec, "input_tokens"), "output_tokens": shared.Get(rec, "output_tokens"),
			"cache_read_tokens": shared.Get(rec, "cache_read_tokens"),
		}), true
}
