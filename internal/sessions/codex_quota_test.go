package sessions

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestCodexQuotaInterruption(t *testing.T) {
	d := setupCalls(t)
	const id = "019d186b-a100-7aaa-8bbb-cccdddeeefff"
	event := func(payload string) string {
		return codexDetailsLine(t, "event_msg", json.RawMessage(payload))
	}
	start := event(`{"type":"task_started","turn_id":"run"}`)
	limited := event(`{"type":"task_complete","turn_id":"run","last_agent_message":null,"error":{"message":"You've hit your usage limit.","codex_error_info":"usage_limit_exceeded"}}`)
	done := event(`{"type":"task_complete","turn_id":"run","last_agent_message":"usage_limit_exceeded"}`)
	cancel := event(`{"type":"turn_aborted","turn_id":"run","reason":"interrupted"}`)
	path := codexDetailsRollout(t, d.codex, id, codexDetailsMeta(t, id, id, "", ""), start)
	check := func(stage string, want bool) {
		t.Helper()
		list := ListAgent("codex")
		if len(list) != 1 || list[0].ID != id {
			t.Fatalf("%s: expected one Codex thread, got %v", stage, list)
		}
		b, err := json.Marshal(list[0])
		if err != nil {
			t.Fatal(err)
		}
		var row struct {
			Interrupted bool `json:"quota_interrupted"`
		}
		if err := json.Unmarshal(b, &row); err != nil || row.Interrupted != want {
			t.Fatalf("%s: want quota_interrupted=%v, got %s (%v)", stage, want, b, err)
		}
	}
	check("running", false)
	appendText(t, path, event(`{"type":"error","codex_error_info":"usage_limit_exceeded"}`)+"\n")
	check("retrying", false)
	appendText(t, path, done+"\n")
	check("succeeded on retry", false)
	appendText(t, path, start+"\n"+cancel+"\n")
	appendText(t, path, limited+"\n")
	check("user stopped", false)
	appendText(t, path, start+"\n"+event(`{"type":"task_complete","turn_id":"run","error":{"message":"usage_limit_exceeded","codex_error_info":"network_error"}}`)+"\n")
	check("network failure", false)
	appendText(t, path, start+"\n"+event(`{"type":"task_complete","turn_id":"other","error":{"codex_error_info":"usage_limit_exceeded"}}`)+"\n")
	check("another turn", false)
	Reset()
	appendText(t, path, limited+"\n")
	check("quota exhausted", true)
	appendText(t, path, limited+"\n")
	check("duplicate completion", true)
	Reset()
	check("restart", true)
	appendText(t, path, event(`{"type":"task_started","turn_id":"next"}`)+"\n")
	check("manually continued", false)
	appendText(t, path, limited+"\n")
	check("late error from the previous turn", false)
	appendText(t, path, event(`{"type":"task_complete","turn_id":"next"}`)+"\n")
	check("completed", false)
	appendText(t, path, start+"\n"+limited+"\n")
	check("interrupted again", true)
	segment := filepath.Join(filepath.Dir(path), "rollout-2026-09-20T11-00-00-"+id+".jsonl")
	writeLines(t, segment, codexDetailsMeta(t, id, id, "", ""))
	check("only metadata in the next segment", true)
	appendText(t, segment, start+"\n"+done+"\n")
	check("continued in another rollout", false)
	appendText(t, segment, start+"\n")
	writeLines(t, filepath.Join(filepath.Dir(path), "rollout-2026-09-20T11-00-00-"+id+"_1.jsonl"), limited)
	check("quota hit across segments", true)
}

func TestCodexQuotaInterruptionBelongsToItsTurn(t *testing.T) {
	d := setupCalls(t)
	const parent, fork = "019d186b-a100-7aaa-8bbb-cccdddeeefff", "019d1f2d-f9c0-7111-8222-333444555666"
	start := codexDetailsLine(t, "event_msg", json.RawMessage(`{"type":"task_started","turn_id":"parent-turn"}`))
	limited := codexDetailsLine(t, "event_msg", json.RawMessage(`{"type":"task_complete","turn_id":"parent-turn","error":{"codex_error_info":"usage_limit_exceeded"}}`))
	codexDetailsRollout(t, d.codex, parent, codexDetailsMeta(t, parent, parent, "", ""), start, limited)
	meta := codexDetailsLine(t, "session_meta", map[string]string{"id": fork, "forked_from_id": parent})
	codexDetailsRollout(t, d.codex, fork, meta, start, limited)
	codexDetailsRollout(t, d.codex, "unknown", codexDetailsMeta(t, "unknown", "unknown", "", ""), limited)
	list := ListAgent("codex")
	if len(list) != 3 {
		t.Fatalf("want three threads, got %v", list)
	}
	for _, s := range list {
		if s.QuotaInterrupted != (s.ID == parent) {
			t.Errorf("only the parent ran that turn, got %+v", s)
		}
	}
}

func TestInterruptedCodexGoalHasAName(t *testing.T) {
	d := setupCalls(t)
	const id = "goal-only"
	path := codexDetailsRollout(t, d.codex, id, codexDetailsMeta(t, id, id, "", ""),
		codexDetailsLine(t, "event_msg", json.RawMessage(`{"type":"thread_goal_updated","threadId":"goal-only","goal":{"objective":"Summarize the project","status":"active"}}`)),
		codexDetailsLine(t, "event_msg", json.RawMessage(`{"type":"task_started","turn_id":"run","turn_attribution":{"turn_trigger":"goal"}}`)),
		codexDetailsLine(t, "event_msg", json.RawMessage(`{"type":"task_complete","turn_id":"run","error":{"codex_error_info":"usage_limit_exceeded"}}`)))
	list := ListAgent("codex")
	if len(list) != 1 || !list[0].QuotaInterrupted || list[0].Title != "Summarize the project" {
		t.Fatalf("interrupted goal without a prompt: %+v", list)
	}
	appendText(t, path, codexDetailsLine(t, "event_msg", json.RawMessage(`{"type":"task_started","turn_id":"another"}`))+"\n")
	list = ListAgent("codex")
	if len(list) != 1 || list[0].QuotaInterrupted || list[0].Title != "" {
		t.Fatalf("next turn: %+v", list)
	}
}
