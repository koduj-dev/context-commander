package mcp

import (
	"context"
	"time"

	"github.com/google/uuid"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/koduj-dev/context-commander/internal/memories"
)

// Memories (docs/adr/0025). What an agent learned about the project and
// wants the next agent — its own next session, or a colleague's — to know,
// tagged with the branch, the ticket and who solved it.

type memoryResult struct {
	ID        string   `json:"id"`
	Project   string   `json:"project,omitempty"`
	Kind      string   `json:"kind"`
	Status    string   `json:"status"`
	Version   int      `json:"version"`
	Title     string   `json:"title"`
	Body      string   `json:"body,omitempty"`
	Branch    string   `json:"branch,omitempty"`
	TicketKey string   `json:"ticket_key,omitempty"`
	TicketURL string   `json:"ticket_url,omitempty"`
	Tags      []string `json:"tags,omitempty"`
	Assignee  string   `json:"assignee,omitempty"`
	// AssignedToYou is what an agent should branch on: a principal id alone
	// does not say whether this session is the one meant.
	AssignedToYou bool   `json:"assigned_to_you,omitempty"`
	AssigneeName  string `json:"assignee_name,omitempty"`
	AuthorName    string `json:"author_name,omitempty"`
	AuthorAgent   string `json:"author_agent,omitempty"`
	PlanID        string `json:"plan_id,omitempty"`
	PlanItemID    string `json:"plan_item_id,omitempty"`
	SupersededBy  string `json:"superseded_by,omitempty"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

// What memory.list and memory.search answer when the caller names no limit.
// An agent's answer stays in its context for the rest of the session, so
// the default is what a first look needs, not everything the server could
// send: a hundred memories with their bodies cost an agent some 28k tokens
// (measured 2026-12-03). The caller asks for more when it wants more.
const (
	memoryListDefault   = 20
	memorySearchDefault = 10
)

func toMemory(m memories.Memory, principalID uuid.UUID, people map[uuid.UUID]memories.Person) memoryResult {
	r := memoryResult{
		ID: m.ID.String(), Kind: m.Kind, Status: m.Status, Version: m.Version, Title: m.Title, Body: m.Body,
		Branch: m.Branch, TicketKey: m.TicketKey, TicketURL: m.TicketURL, Tags: m.Tags,
		AuthorName: people[m.CreatedBy].Name, AuthorAgent: m.CreatedByAgent,
		CreatedAt: m.CreatedAt.Format(time.RFC3339), UpdatedAt: m.UpdatedAt.Format(time.RFC3339),
	}
	if m.Assignee != nil {
		r.Assignee, r.AssignedToYou, r.AssigneeName = m.Assignee.String(), *m.Assignee == principalID, people[*m.Assignee].Name
	}
	str := func(id *uuid.UUID) string {
		if id == nil {
			return ""
		}
		return id.String()
	}
	r.PlanID, r.PlanItemID, r.SupersededBy = str(m.PlanID), str(m.PlanItemID), str(m.SupersededBy)
	return r
}

type supersedeResult struct {
	// Outcome is accepted (in force), proposed (waits for a person),
	// archived or active.
	Outcome        string       `json:"outcome"`
	SupersessionID string       `json:"supersession_id,omitempty"`
	Next           string       `json:"next,omitempty"`
	Memory         memoryResult `json:"memory"`
}

type lineageMemory struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Status    string `json:"status"`
	Title     string `json:"title"`
	CreatedAt string `json:"created_at"`
}

type lineageLink struct {
	ID        string `json:"id"`
	Old       string `json:"old"`
	New       string `json:"new"`
	Status    string `json:"status"`
	Reason    string `json:"reason,omitempty"`
	By        string `json:"by,omitempty"`
	ByAgent   string `json:"by_agent,omitempty"`
	At        string `json:"at"`
	DecidedBy string `json:"decided_by,omitempty"`
	Note      string `json:"note,omitempty"`
}

type lineageResult struct {
	Memories  []lineageMemory `json:"memories"`
	Links     []lineageLink   `json:"links"`
	Truncated bool            `json:"truncated,omitempty"`
}

type memoryVersionResult struct {
	Version   int      `json:"version"`
	Current   bool     `json:"current,omitempty"`
	Kind      string   `json:"kind"`
	Title     string   `json:"title"`
	Body      string   `json:"body,omitempty"`
	Branch    string   `json:"branch,omitempty"`
	TicketKey string   `json:"ticket_key,omitempty"`
	Tags      []string `json:"tags,omitempty"`
	By        string   `json:"by,omitempty"`
	ByAgent   string   `json:"by_agent,omitempty"`
	At        string   `json:"at"`
}

type historyResult struct {
	Versions []memoryVersionResult `json:"versions"`
}

// assigneeArg reads the "me" / "none" / principal-id convention plan tools
// use for an assignee.
func assigneeArg(s string, principalID uuid.UUID) (set bool, id *uuid.UUID, err error) {
	switch s {
	case "":
		return false, nil, nil
	case "me":
		me := principalID
		return true, &me, nil
	case "none":
		return true, nil, nil
	}
	a, err := uuid.Parse(s)
	if err != nil {
		return false, nil, err
	}
	return true, &a, nil
}

func registerMemoryTools(server *sdkmcp.Server, deps Deps, principalID, clientID uuid.UUID) {
	resolve := projectResolver(deps, principalID)

	type createArgs struct {
		Project    string   `json:"project" jsonschema:"project path \"namespace/slug\""`
		Kind       string   `json:"kind,omitempty" jsonschema:"decision, finding, gotcha, note (default), status or other"`
		Title      string   `json:"title" jsonschema:"one line a colleague would search for: what was decided or found"`
		Body       string   `json:"body,omitempty" jsonschema:"the detail, in markdown: why, evidence, how to reproduce, what to do instead"`
		Branch     string   `json:"branch,omitempty" jsonschema:"the git branch the work happened on (git branch --show-current); fill it whenever you know it"`
		TicketKey  string   `json:"ticket_key,omitempty" jsonschema:"the ticket in the team's tracker, e.g. PROJ-123; fill it whenever the task names one"`
		TicketURL  string   `json:"ticket_url,omitempty" jsonschema:"absolute http(s) link to that ticket"`
		Tags       []string `json:"tags,omitempty" jsonschema:"up to 20 short labels, stored lowercased, e.g. billing, migration"`
		Assignee   string   `json:"assignee,omitempty" jsonschema:"who solved or owns this: \"me\", or a member's principal ID; omitted means nobody in particular"`
		PlanID     string   `json:"plan_id,omitempty" jsonschema:"the plan this came out of, if any"`
		PlanItemID string   `json:"plan_item_id,omitempty" jsonschema:"the plan step this came out of, if any"`
	}
	sdkmcp.AddTool(server, &sdkmcp.Tool{
		Name: "memory.create",
		Description: "Write down something the next agent or colleague on this project should know, so it is not lost " +
			"with your conversation. Write one when you make or learn a decision, find a non-obvious cause, hit a gotcha " +
			"(something that looks right and is not), or reach a status worth handing on — not for routine progress, " +
			"which belongs in plan.update_item. Fill branch and ticket_key/ticket_url whenever you know them: they are " +
			"how the team filters memories. Search first (memory.search) and supersede an outdated memory rather than " +
			"contradicting it with a second one.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, args createArgs) (*sdkmcp.CallToolResult, memoryResult, error) {
		projectID, err := resolve(ctx, args.Project)
		if err != nil {
			return nil, memoryResult{}, err
		}
		_, assignee, err := assigneeArg(args.Assignee, principalID)
		if err != nil {
			return nil, memoryResult{}, err
		}
		planID, err := parseOptionalUUID(args.PlanID)
		if err != nil {
			return nil, memoryResult{}, err
		}
		itemID, err := parseOptionalUUID(args.PlanItemID)
		if err != nil {
			return nil, memoryResult{}, err
		}
		m, err := deps.Memories.Create(ctx, principalID, &clientID, projectID, memories.NewMemory{
			Kind: args.Kind, Title: args.Title, Body: args.Body, Branch: args.Branch,
			TicketKey: args.TicketKey, TicketURL: args.TicketURL, Tags: args.Tags,
			Assignee: assignee, PlanID: planID, PlanItemID: itemID,
		})
		if err != nil {
			return nil, memoryResult{}, err
		}
		return nil, toMemory(m, principalID, nil), nil
	})

	type getArgs struct {
		Project  string `json:"project" jsonschema:"project path \"namespace/slug\""`
		MemoryID string `json:"memory_id" jsonschema:"memory ID"`
	}
	sdkmcp.AddTool(server, &sdkmcp.Tool{
		Name:        "memory.get",
		Description: "One memory with its whole body and metadata. Search and list return titles and snippets; this returns the rest.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, args getArgs) (*sdkmcp.CallToolResult, memoryResult, error) {
		projectID, err := resolve(ctx, args.Project)
		if err != nil {
			return nil, memoryResult{}, err
		}
		id, err := uuid.Parse(args.MemoryID)
		if err != nil {
			return nil, memoryResult{}, err
		}
		m, err := deps.Memories.Get(ctx, principalID, projectID, id)
		if err != nil {
			return nil, memoryResult{}, err
		}
		people, err := deps.Memories.People(ctx, principalID, []memories.Memory{m})
		if err != nil {
			return nil, memoryResult{}, err
		}
		return nil, toMemory(m, principalID, people), nil
	})

	type updateArgs struct {
		Project         string    `json:"project" jsonschema:"project path \"namespace/slug\""`
		MemoryID        string    `json:"memory_id" jsonschema:"memory ID"`
		ExpectedVersion int       `json:"expected_version" jsonschema:"the version you read; a stale one is refused so you do not overwrite a colleague's edit"`
		Kind            *string   `json:"kind,omitempty" jsonschema:"decision, finding, gotcha, note, status or other"`
		Title           *string   `json:"title,omitempty" jsonschema:"replace the title"`
		Body            *string   `json:"body,omitempty" jsonschema:"replace the body"`
		Branch          *string   `json:"branch,omitempty" jsonschema:"replace the branch; empty string clears it"`
		TicketKey       *string   `json:"ticket_key,omitempty" jsonschema:"replace the ticket key; empty string clears it"`
		TicketURL       *string   `json:"ticket_url,omitempty" jsonschema:"replace the ticket link; empty string clears it"`
		Tags            *[]string `json:"tags,omitempty" jsonschema:"replace every tag"`
		Assignee        string    `json:"assignee,omitempty" jsonschema:"\"me\", \"none\", or a member's principal ID; omitted leaves it"`
	}
	sdkmcp.AddTool(server, &sdkmcp.Tool{
		Name: "memory.update",
		Description: "Correct or complete a memory: its text, kind, branch, ticket, tags or assignee. Needs the version you read. " +
			"The version it replaces is kept (memory.history). A decision's labels are yours to fix, but its title, " +
			"body and kind are changed only by a person: propose a new decision with memory.supersede instead. " +
			"When what a memory says is no longer true, prefer " +
			"memory.supersede with a new memory and a reason, so the old reasoning and why it changed stay findable.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, args updateArgs) (*sdkmcp.CallToolResult, memoryResult, error) {
		projectID, err := resolve(ctx, args.Project)
		if err != nil {
			return nil, memoryResult{}, err
		}
		id, err := uuid.Parse(args.MemoryID)
		if err != nil {
			return nil, memoryResult{}, err
		}
		u := memories.Update{
			ExpectedVersion: args.ExpectedVersion, Kind: args.Kind, Title: args.Title, Body: args.Body,
			Branch: args.Branch, TicketKey: args.TicketKey, TicketURL: args.TicketURL, Tags: args.Tags,
		}
		if u.AssigneeSet, u.Assignee, err = assigneeArg(args.Assignee, principalID); err != nil {
			return nil, memoryResult{}, err
		}
		m, err := deps.Memories.Update(ctx, principalID, &clientID, projectID, id, u)
		if err != nil {
			return nil, memoryResult{}, err
		}
		return nil, toMemory(m, principalID, nil), nil
	})

	type supersedeArgs struct {
		Project      string `json:"project" jsonschema:"project path \"namespace/slug\""`
		MemoryID     string `json:"memory_id" jsonschema:"the memory that is no longer current"`
		SupersededBy string `json:"superseded_by,omitempty" jsonschema:"the memory that replaces it (create that first); required unless status is given"`
		Reason       string `json:"reason,omitempty" jsonschema:"why it is replaced: what changed, what was learned; required with superseded_by"`
		Status       string `json:"status,omitempty" jsonschema:"instead of superseding: archived (kept, no longer current) or active (bring an archived one back)"`
	}
	sdkmcp.AddTool(server, &sdkmcp.Tool{
		Name: "memory.supersede",
		Description: "Retire a memory that is no longer true: name the newer memory that replaces it (create that first) " +
			"and say why, or set status archived when nothing replaces it. Nothing is deleted: retired memories stay readable " +
			"and memory.lineage shows what replaced what and why, but they leave the default list, search and " +
			"context.bootstrap. A decision can be replaced only by a decision, and when you replace one it is only " +
			"proposed: a person accepts it in the interface, and until then the old decision stays in force.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, args supersedeArgs) (*sdkmcp.CallToolResult, supersedeResult, error) {
		projectID, err := resolve(ctx, args.Project)
		if err != nil {
			return nil, supersedeResult{}, err
		}
		id, err := uuid.Parse(args.MemoryID)
		if err != nil {
			return nil, supersedeResult{}, err
		}
		if args.SupersededBy == "" {
			m, err := deps.Memories.SetStatus(ctx, principalID, projectID, id, args.Status)
			if err != nil {
				return nil, supersedeResult{}, err
			}
			return nil, supersedeResult{Outcome: m.Status, Memory: toMemory(m, principalID, nil)}, nil
		}
		by, err := uuid.Parse(args.SupersededBy)
		if err != nil {
			return nil, supersedeResult{}, err
		}
		sp, err := deps.Memories.Supersede(ctx, principalID, &clientID, projectID, id, by, args.Reason)
		if err != nil {
			return nil, supersedeResult{}, err
		}
		m, err := deps.Memories.Get(ctx, principalID, projectID, id)
		if err != nil {
			return nil, supersedeResult{}, err
		}
		out := supersedeResult{Outcome: sp.Status, SupersessionID: sp.ID.String(), Memory: toMemory(m, principalID, nil)}
		if sp.Status == memories.SupersessionProposed {
			out.Next = "Proposed, not in force: a person accepts or rejects it in the interface. Until then the old decision stands; tell your user."
		}
		return nil, out, nil
	})

	type memoryRef struct {
		Project  string `json:"project" jsonschema:"project path \"namespace/slug\""`
		MemoryID string `json:"memory_id"`
	}
	sdkmcp.AddTool(server, &sdkmcp.Tool{
		Name: "memory.lineage",
		Description: "What a memory replaced and what replaced it, in both directions, with each replacement's reason, " +
			"who made it and whether it is in force or only proposed. Use it when you land on a superseded memory, " +
			"or before acting on a decision, to see what holds now and why it changed.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, args memoryRef) (*sdkmcp.CallToolResult, lineageResult, error) {
		projectID, err := resolve(ctx, args.Project)
		if err != nil {
			return nil, lineageResult{}, err
		}
		id, err := uuid.Parse(args.MemoryID)
		if err != nil {
			return nil, lineageResult{}, err
		}
		l, err := deps.Memories.Lineage(ctx, principalID, projectID, id)
		if err != nil {
			return nil, lineageResult{}, err
		}
		var who []*uuid.UUID
		for _, sp := range l.Links {
			who = append(who, sp.CreatedBy, sp.DecidedBy)
		}
		people, err := deps.Memories.Names(ctx, principalID, who)
		if err != nil {
			return nil, lineageResult{}, err
		}
		out := lineageResult{Truncated: l.Truncated, Memories: []lineageMemory{}, Links: []lineageLink{}}
		for _, m := range l.Memories {
			out.Memories = append(out.Memories, lineageMemory{ID: m.ID.String(), Kind: m.Kind, Status: m.Status, Title: m.Title,
				CreatedAt: m.CreatedAt.Format(time.RFC3339)})
		}
		for _, sp := range l.Links {
			link := lineageLink{ID: sp.ID.String(), Old: sp.Old.String(), New: sp.New.String(), Status: sp.Status, Reason: sp.Reason,
				ByAgent: sp.CreatedVia, At: sp.CreatedAt.Format(time.RFC3339), Note: sp.Note}
			if sp.CreatedBy != nil {
				link.By = people[*sp.CreatedBy].Name
			}
			if sp.DecidedBy != nil {
				link.DecidedBy = people[*sp.DecidedBy].Name
			}
			out.Links = append(out.Links, link)
		}
		return nil, out, nil
	})

	sdkmcp.AddTool(server, &sdkmcp.Tool{
		Name: "memory.history",
		Description: "Every version of a memory, the current one first, with who wrote each and when: what it said before " +
			"it was corrected. Edits never overwrite a memory's past.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, args memoryRef) (*sdkmcp.CallToolResult, historyResult, error) {
		projectID, err := resolve(ctx, args.Project)
		if err != nil {
			return nil, historyResult{}, err
		}
		id, err := uuid.Parse(args.MemoryID)
		if err != nil {
			return nil, historyResult{}, err
		}
		list, err := deps.Memories.History(ctx, principalID, projectID, id)
		if err != nil {
			return nil, historyResult{}, err
		}
		var who []*uuid.UUID
		for _, v := range list {
			who = append(who, v.WrittenBy)
		}
		people, err := deps.Memories.Names(ctx, principalID, who)
		if err != nil {
			return nil, historyResult{}, err
		}
		out := historyResult{Versions: []memoryVersionResult{}}
		for _, v := range list {
			vr := memoryVersionResult{Version: v.Version, Current: v.Current, Kind: v.Kind, Title: v.Title, Body: v.Body,
				Branch: v.Branch, TicketKey: v.TicketKey, Tags: v.Tags, ByAgent: v.WrittenVia, At: v.WrittenAt.Format(time.RFC3339)}
			if v.WrittenBy != nil {
				vr.By = people[*v.WrittenBy].Name
			}
			out.Versions = append(out.Versions, vr)
		}
		return nil, out, nil
	})

	// filterArgs are the metadata filters list and search share.
	type filterArgs struct {
		Kind          string `json:"kind,omitempty" jsonschema:"only this kind"`
		Branch        string `json:"branch,omitempty" jsonschema:"only memories recorded on this git branch"`
		TicketKey     string `json:"ticket_key,omitempty" jsonschema:"only memories about this ticket"`
		Tag           string `json:"tag,omitempty" jsonschema:"only memories with this tag"`
		Assignee      string `json:"assignee,omitempty" jsonschema:"only memories assigned to this principal ID, or \"me\""`
		Author        string `json:"author,omitempty" jsonschema:"only memories written by this principal ID, or \"me\""`
		Status        string `json:"status,omitempty" jsonschema:"active (default), superseded, archived, or any"`
		CreatedAfter  string `json:"created_after,omitempty" jsonschema:"RFC 3339 time"`
		CreatedBefore string `json:"created_before,omitempty" jsonschema:"RFC 3339 time"`
	}
	toFilter := func(a filterArgs) (memories.Filter, error) {
		f := memories.Filter{Kind: a.Kind, Branch: a.Branch, TicketKey: a.TicketKey, Tag: a.Tag, Status: a.Status}
		who := func(s string) (*uuid.UUID, error) {
			if s == "me" {
				me := principalID
				return &me, nil
			}
			return parseOptionalUUID(s)
		}
		when := func(s string) (*time.Time, error) {
			if s == "" {
				return nil, nil
			}
			t, err := time.Parse(time.RFC3339, s)
			return &t, err
		}
		var err error
		if f.Assignee, err = who(a.Assignee); err != nil {
			return f, err
		}
		if f.Author, err = who(a.Author); err != nil {
			return f, err
		}
		if f.CreatedAfter, err = when(a.CreatedAfter); err != nil {
			return f, err
		}
		f.CreatedBefore, err = when(a.CreatedBefore)
		return f, err
	}

	type listArgs struct {
		Project string `json:"project" jsonschema:"project path \"namespace/slug\""`
		filterArgs
		Limit  int    `json:"limit,omitempty" jsonschema:"page size (default 20, max 500)"`
		Cursor string `json:"cursor,omitempty" jsonschema:"next_cursor from the previous page; newest first"`
	}
	sdkmcp.AddTool(server, &sdkmcp.Tool{
		Name: "memory.list",
		Description: "The project's memories, newest first, narrowed by metadata — everything on a branch, about a ticket, " +
			"of a kind, by an author. Bodies are included; use memory.search to find memories by their words.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, args listArgs) (*sdkmcp.CallToolResult, pagedResult[memoryResult], error) {
		projectID, err := resolve(ctx, args.Project)
		if err != nil {
			return nil, pagedResult[memoryResult]{}, err
		}
		f, err := toFilter(args.filterArgs)
		if err != nil {
			return nil, pagedResult[memoryResult]{}, err
		}
		limit := args.Limit
		if limit <= 0 {
			limit = memoryListDefault
		}
		page, err := deps.Memories.List(ctx, principalID, projectID, f, pagingOptions(limit, args.Cursor))
		if err != nil {
			return nil, pagedResult[memoryResult]{}, err
		}
		people, err := deps.Memories.People(ctx, principalID, page.Items)
		if err != nil {
			return nil, pagedResult[memoryResult]{}, err
		}
		out := make([]memoryResult, 0, len(page.Items))
		for _, m := range page.Items {
			out = append(out, toMemory(m, principalID, people))
		}
		return nil, paged(out, page.NextCursor), nil
	})

	type searchArgs struct {
		Project string `json:"project,omitempty" jsonschema:"project path \"namespace/slug\"; leave it out to search every project you can read"`
		Query   string `json:"query" jsonschema:"words to find in memory titles and bodies, or a question or description to match by meaning"`
		Mode    string `json:"mode,omitempty" jsonschema:"text (the words), semantic (similar meaning, any language), or hybrid (both); default hybrid when the server has semantic search, text otherwise"`
		Limit   int    `json:"limit,omitempty" jsonschema:"how many hits, best first (default 10, max 100)"`
		filterArgs
	}
	type searchHit struct {
		memoryResult
		Match   string  `json:"match"`
		Snippet string  `json:"snippet,omitempty"`
		Score   float64 `json:"score,omitempty"`
	}
	// An object, not a bare array, so a bounded answer can say it was
	// bounded (see plan.search), which mode answered, and whether a hybrid
	// search had to fall back to text.
	type searchResult struct {
		Items     []searchHit `json:"items"`
		Truncated bool        `json:"truncated"`
		Mode      string      `json:"mode"`
		Degraded  bool        `json:"degraded,omitempty"`
	}
	toSearchResult := func(res memories.SearchResult) searchResult {
		paths := map[uuid.UUID]string{}
		for _, p := range res.Projects {
			paths[p.ID] = p.Path
		}
		out := searchResult{Items: []searchHit{}, Truncated: res.Truncated, Mode: res.Mode, Degraded: res.Degraded}
		for _, h := range res.Hits {
			r := toMemory(h.Memory, principalID, res.People)
			r.Body, r.Project = "", paths[h.Memory.ProjectID]
			out.Items = append(out.Items, searchHit{memoryResult: r, Match: h.Match, Snippet: h.Snippet, Score: h.Score})
		}
		return out
	}
	sdkmcp.AddTool(server, &sdkmcp.Tool{
		Name: "memory.search",
		Description: "Find what the team already knows before you start: search memories by words, optionally narrowed " +
			"by branch, ticket, kind, tag or author. Run it when you pick up a task — with the ticket key or the branch " +
			"if you have one — so you do not rediscover a known gotcha or reopen a settled decision. mode text matches " +
			"words (title matches first, then body, newest first within each); semantic finds memories similar in meaning, " +
			"in any language, even with none of your words; hybrid (the default when the server has semantic search) " +
			"fuses both. The best 10 hits unless limit asks for more (at most 100), each with a snippet (memory.get has the whole body). Only active memories unless " +
			"status says otherwise. Without a project it searches every project you can read (at most 50). `truncated` " +
			"true means a bound cut the answer: add a filter or narrow the query. `degraded` true means semantic ranking " +
			"was unavailable and the answer is by words only.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, args searchArgs) (*sdkmcp.CallToolResult, searchResult, error) {
		f, err := toFilter(args.filterArgs)
		if err != nil {
			return nil, searchResult{}, err
		}
		var res memories.SearchResult
		if args.Project == "" {
			res, err = deps.Memories.SearchAll(ctx, principalID, args.Query, args.Mode, f)
		} else {
			projectID, rerr := resolve(ctx, args.Project)
			if rerr != nil {
				return nil, searchResult{}, rerr
			}
			res, err = deps.Memories.Search(ctx, principalID, projectID, args.Query, args.Mode, f)
		}
		if err != nil {
			return nil, searchResult{}, err
		}
		out := toSearchResult(res)
		limit := args.Limit
		if limit <= 0 {
			limit = memorySearchDefault
		}
		if len(out.Items) > limit {
			out.Items, out.Truncated = out.Items[:limit], true
		}
		return nil, out, nil
	})

	type relatedArgs struct {
		Project  string `json:"project" jsonschema:"project path \"namespace/slug\""`
		MemoryID string `json:"memory_id" jsonschema:"the memory to find neighbours of"`
		Limit    int    `json:"limit,omitempty" jsonschema:"how many (default 5, max 20)"`
	}
	sdkmcp.AddTool(server, &sdkmcp.Tool{
		Name: "memory.related",
		Description: "The project's active memories most similar in meaning to one memory, most similar first — what else " +
			"the team recorded about the same thing, in any wording or language. Use it after memory.get when a memory " +
			"is relevant, to find the decisions and gotchas around it. Needs semantic search on the server; without it " +
			"this is an error and memory.search with mode text is what remains.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, args relatedArgs) (*sdkmcp.CallToolResult, searchResult, error) {
		projectID, err := resolve(ctx, args.Project)
		if err != nil {
			return nil, searchResult{}, err
		}
		id, err := uuid.Parse(args.MemoryID)
		if err != nil {
			return nil, searchResult{}, err
		}
		res, err := deps.Memories.Related(ctx, principalID, projectID, id, args.Limit)
		if err != nil {
			return nil, searchResult{}, err
		}
		return nil, toSearchResult(res), nil
	})
}
