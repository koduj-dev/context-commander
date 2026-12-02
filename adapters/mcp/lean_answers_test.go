package mcp_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// An agent's answer stays in its context for the rest of the session, so
// what it gets without asking is what a first look needs. Teams reported
// beta.8 costing them tens of thousands of tokens a session: every skill's
// full text in context.bootstrap, and a hundred memories in every
// memory.list and memory.search. These pin the defaults and that asking for
// more still works.
func TestAgentsGetLeanAnswersUnlessTheyAskForMore(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	s, err := f.connect(ctx, f.newUserWithToken("lean@example.test"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	const project = "lean/work"
	proj := callTool[projectResult](t, ctx, s, "project.create", map[string]any{"project": project, "name": "Work"})

	skillText := strings.Repeat("Review every error path.\n", 40)
	type skillVersion struct {
		ID      string `json:"id"`
		SkillID string `json:"skill_id"`
	}
	v := callTool[skillVersion](t, ctx, s, "skill.publish", map[string]any{
		"scope": "project", "scope_ref": project, "name": "code-review", "content": skillText,
	})
	callTool[map[string]any](t, ctx, s, "skill.install", map[string]any{
		"project": project, "scope": "project", "scope_ref": proj.ID, "skill_id": v.SkillID, "skill_version_id": v.ID,
	})

	const memories = 25
	for i := range memories {
		callTool[memoryToolResult](t, ctx, s, "memory.create", map[string]any{
			"project": project, "kind": "gotcha", "title": fmt.Sprintf("Deploy gotcha %d", i),
			"body": "The deploy step fails when the cache is cold.",
		})
	}

	t.Run("bootstrap lists skills by size and carries their text only when asked", func(t *testing.T) {
		type pack struct {
			Skills []struct {
				SkillVersionID string `json:"skill_version_id"`
				Name           string `json:"name"`
				SizeBytes      int    `json:"size_bytes"`
				Content        string `json:"content"`
			} `json:"skills"`
			Budget struct {
				LimitBytes int `json:"limit_bytes"`
			} `json:"budget"`
		}
		lean := callTool[pack](t, ctx, s, "context.bootstrap", map[string]any{"project": project})
		if len(lean.Skills) != 1 || lean.Skills[0].Content != "" || lean.Skills[0].SizeBytes != len(skillText) ||
			lean.Skills[0].SkillVersionID != v.ID {
			t.Fatalf("default skills = %+v, want code-review listed with its version and size and no content", lean.Skills)
		}
		if lean.Budget.LimitBytes != 64*1024 {
			t.Errorf("default budget = %d, want 65536", lean.Budget.LimitBytes)
		}
		full := callTool[pack](t, ctx, s, "context.bootstrap", map[string]any{"project": project, "skill_content": true})
		if len(full.Skills) != 1 || full.Skills[0].Content != skillText {
			t.Fatalf("skills with skill_content = %+v, want the full text", full.Skills)
		}
		// The listed version is enough to fetch it.
		got := callTool[struct {
			Content string `json:"content"`
		}](t, ctx, s, "skill.get", map[string]any{"skill_version_id": lean.Skills[0].SkillVersionID})
		if got.Content != skillText {
			t.Errorf("skill.get with the listed version returned %d bytes, want the skill", len(got.Content))
		}
	})

	t.Run("memory.list answers 20 unless asked for more", func(t *testing.T) {
		page := callTool[pagedResult[memoryToolResult]](t, ctx, s, "memory.list", map[string]any{"project": project})
		if len(page.Items) != 20 || page.NextCursor == "" {
			t.Fatalf("default page = %d items, cursor %q; want 20 and a cursor to the rest", len(page.Items), page.NextCursor)
		}
		rest := callToolList[memoryToolResult](t, ctx, s, "memory.list", map[string]any{"project": project, "cursor": page.NextCursor})
		if len(rest) != memories-20 {
			t.Errorf("second page = %d, want %d", len(rest), memories-20)
		}
		if all := callToolList[memoryToolResult](t, ctx, s, "memory.list", map[string]any{"project": project, "limit": 100}); len(all) != memories {
			t.Errorf("limit 100 = %d, want %d", len(all), memories)
		}
	})

	t.Run("memory.search answers the best 10 unless asked for more", func(t *testing.T) {
		lean := callTool[memorySearchToolResult](t, ctx, s, "memory.search", map[string]any{"project": project, "query": "deploy"})
		if len(lean.Items) != 10 || !lean.Truncated {
			t.Fatalf("default search = %d hits, truncated %v; want 10, truncated", len(lean.Items), lean.Truncated)
		}
		all := callTool[memorySearchToolResult](t, ctx, s, "memory.search", map[string]any{"project": project, "query": "deploy", "limit": 100})
		if len(all.Items) != memories || all.Truncated {
			t.Fatalf("limit 100 = %d hits, truncated %v; want %d, not truncated", len(all.Items), all.Truncated, memories)
		}
		for i := range lean.Items {
			if lean.Items[i].ID != all.Items[i].ID {
				t.Fatalf("hit %d differs between the default and limit 100: the default is not the best first", i)
			}
		}
		exact := callTool[memorySearchToolResult](t, ctx, s, "memory.search", map[string]any{"project": project, "query": "deploy", "limit": memories})
		if len(exact.Items) != memories || exact.Truncated {
			t.Errorf("limit equal to the hits = %d, truncated %v; nothing was cut", len(exact.Items), exact.Truncated)
		}
	})
}
