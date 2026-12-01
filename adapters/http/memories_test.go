package http_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

type memoryBody struct {
	ID           string   `json:"id"`
	Kind         string   `json:"kind"`
	Status       string   `json:"status"`
	Version      int      `json:"version"`
	Title        string   `json:"title"`
	Body         string   `json:"body"`
	Branch       string   `json:"branch"`
	TicketKey    string   `json:"ticket_key"`
	TicketURL    string   `json:"ticket_url"`
	Tags         []string `json:"tags"`
	Assignee     string   `json:"assignee"`
	SupersededBy string   `json:"superseded_by"`
	CreatedBy    string   `json:"created_by"`
	Project      string   `json:"project"`
	Match        string   `json:"match"`
	Snippet      string   `json:"snippet"`
}

func TestMemoriesOverHTTP(t *testing.T) {
	f := newFixture(t)
	owner := f.newUserWithToken("mem-owner@example.test")
	reader := f.newUserWithToken("mem-reader@example.test")
	f.createProject(owner, "mem-owner/work", "Work")
	memberBody, _ := json.Marshal(map[string]string{"principal_id": f.principalIDOf(reader), "role": "READER"})
	f.mustDo(http.MethodPost, "/v1/projects/mem-owner/work/members", owner, memberBody, http.StatusNoContent, "add reader")
	base := "/v1/projects/mem-owner/work/memories"

	var created memoryBody
	mustJSON(t, f.mustDo(http.MethodPost, base+"/", owner, []byte(fmt.Sprintf(`{
		"kind":"finding","title":"Index on created_at fixes the slow list","body":"EXPLAIN showed a seq scan.",
		"branch":"perf/list","ticket_key":"PROJ-5","ticket_url":"https://tracker.example.test/PROJ-5",
		"tags":["Perf","db"],"assignee":%q}`, f.principalIDOf(owner))), http.StatusCreated, "create memory"), &created)
	if created.Version != 1 || created.Status != "active" || created.Branch != "perf/list" || fmt.Sprint(created.Tags) != "[perf db]" || created.Assignee == "" {
		t.Fatalf("created %+v", created)
	}
	f.mustDo(http.MethodPost, base+"/", owner, []byte(`{"title":"Unrelated note"}`), http.StatusCreated, "second memory")

	// A link the interface would render is refused unless it is http(s).
	f.mustDo(http.MethodPost, base+"/", owner, []byte(`{"title":"x","ticket_url":"javascript:alert(1)"}`), http.StatusBadRequest, "script url")
	f.mustDo(http.MethodPost, base+"/", reader, []byte(`{"title":"x"}`), http.StatusForbidden, "reader create")

	var list struct {
		Items      []memoryBody                     `json:"items"`
		NextCursor string                           `json:"next_cursor"`
		People     map[string]struct{ Name string } `json:"people"`
	}
	mustJSON(t, f.mustDo(http.MethodGet, base+"/?branch=perf/list", reader, nil, http.StatusOK, "list by branch"), &list)
	if len(list.Items) != 1 || list.Items[0].ID != created.ID || list.People[created.CreatedBy].Name == "" {
		t.Errorf("list by branch %+v", list)
	}
	mustJSON(t, f.mustDo(http.MethodGet, base+"/?limit=1", reader, nil, http.StatusOK, "first page"), &list)
	if len(list.Items) != 1 || list.NextCursor == "" {
		t.Errorf("first page %+v", list)
	}
	cursor := list.NextCursor
	list.NextCursor = "" // omitted on the last page, so it must not linger from the first
	mustJSON(t, f.mustDo(http.MethodGet, base+"/?limit=1&cursor="+cursor, reader, nil, http.StatusOK, "second page"), &list)
	if len(list.Items) != 1 || list.Items[0].ID != created.ID || list.NextCursor != "" {
		t.Errorf("second page %+v", list)
	}
	f.mustDo(http.MethodGet, base+"/?kind=rumour", reader, nil, http.StatusBadRequest, "unknown kind")
	f.mustDo(http.MethodGet, base+"/?assignee=me", reader, nil, http.StatusBadRequest, "malformed assignee")

	var facets struct {
		Kinds     []string `json:"kinds"`
		Branches  []string `json:"branches"`
		Tickets   []string `json:"tickets"`
		Tags      []string `json:"tags"`
		Assignees []string `json:"assignees"`
	}
	mustJSON(t, f.mustDo(http.MethodGet, base+"/facets", reader, nil, http.StatusOK, "facets"), &facets)
	if len(facets.Kinds) != 6 || fmt.Sprint(facets.Branches) != "[perf/list]" || fmt.Sprint(facets.Tickets) != "[PROJ-5]" ||
		len(facets.Tags) != 2 || len(facets.Assignees) != 1 {
		t.Errorf("facets %+v", facets)
	}

	var hits struct {
		Items     []memoryBody `json:"items"`
		Truncated bool         `json:"truncated"`
	}
	mustJSON(t, f.mustDo(http.MethodGet, base+"/search?q=seq+scan&ticket=PROJ-5", reader, nil, http.StatusOK, "search"), &hits)
	if len(hits.Items) != 1 || hits.Items[0].Match != "body" || hits.Items[0].Body != "" || hits.Truncated {
		t.Errorf("search %+v", hits)
	}
	mustJSON(t, f.mustDo(http.MethodGet, "/v1/me/memories/search?q=index", reader, nil, http.StatusOK, "search mine"), &hits)
	if len(hits.Items) != 1 || hits.Items[0].Project != "mem-owner/work" {
		t.Errorf("search across projects %+v", hits)
	}
	f.mustDo(http.MethodGet, base+"/search", reader, nil, http.StatusBadRequest, "search with no query")

	// Edits need the current version; assignee null clears it.
	var edited memoryBody
	mustJSON(t, f.mustDo(http.MethodPatch, base+"/"+created.ID, owner, []byte(`{"expected_version":1,"assignee":null,"tags":["perf"]}`),
		http.StatusOK, "edit"), &edited)
	if edited.Version != 2 || edited.Assignee != "" || fmt.Sprint(edited.Tags) != "[perf]" || edited.Title != created.Title {
		t.Errorf("edited %+v", edited)
	}
	f.mustDo(http.MethodPatch, base+"/"+created.ID, owner, []byte(`{"expected_version":1,"title":"lost"}`), http.StatusConflict, "stale edit")

	var archived memoryBody
	mustJSON(t, f.mustDo(http.MethodPost, base+"/"+created.ID+"/status", owner, []byte(`{"status":"archived"}`), http.StatusOK, "archive"), &archived)
	if archived.Status != "archived" {
		t.Errorf("archived %+v", archived)
	}
	mustJSON(t, f.mustDo(http.MethodGet, base+"/?status=archived", reader, nil, http.StatusOK, "archived list"), &list)
	if len(list.Items) != 1 {
		t.Errorf("archived list %+v", list.Items)
	}

	var got memoryBody
	mustJSON(t, f.mustDo(http.MethodGet, base+"/"+created.ID, reader, nil, http.StatusOK, "get"), &got)
	if got.Body != "EXPLAIN showed a seq scan." {
		t.Errorf("get %+v", got)
	}
	// Nobody deletes a memory, not even its project's OWNER (docs/adr/0045).
	f.mustDo(http.MethodDelete, base+"/"+created.ID, owner, nil, http.StatusMethodNotAllowed, "delete")
	f.mustDo(http.MethodGet, base+"/"+created.ID, owner, nil, http.StatusOK, "still there")

	// An outsider cannot reach the project's memories at all.
	outsider := f.newUserWithToken("mem-outsider@example.test")
	resp := f.do(http.MethodGet, base+"/", outsider, nil)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusForbidden {
		t.Errorf("outsider list: %d", resp.StatusCode)
	}
}

type supersessionBody struct {
	ID             string `json:"id"`
	Old            string `json:"old"`
	New            string `json:"new"`
	Status         string `json:"status"`
	Reason         string `json:"reason"`
	CreatedBy      string `json:"created_by"`
	CreatedByAgent string `json:"created_by_agent"`
	DecidedBy      string `json:"decided_by"`
	DecidedAt      string `json:"decided_at"`
	Note           string `json:"note"`
}

// Replacing memories over HTTP: a reason is required, a fact is replaced
// at once, a decision through a token is only proposed and a person in the
// interface decides; versions and the lineage read back (docs/adr/0045).
func TestMemoryLineageOverHTTP(t *testing.T) {
	f := newFixture(t)
	owner := f.newUserWithToken("lin-owner@example.test")
	reader := f.newUserWithToken("lin-reader@example.test")
	f.createProject(owner, "lin-owner/work", "Work")
	memberBody, _ := json.Marshal(map[string]string{"principal_id": f.principalIDOf(reader), "role": "READER"})
	f.mustDo(http.MethodPost, "/v1/projects/lin-owner/work/members", owner, memberBody, http.StatusNoContent, "add reader")
	base := "/v1/projects/lin-owner/work/memories"
	create := func(kind, title string) memoryBody {
		var m memoryBody
		mustJSON(t, f.mustDo(http.MethodPost, base+"/", owner, []byte(fmt.Sprintf(`{"kind":%q,"title":%q}`, kind, title)), http.StatusCreated, "create "+title), &m)
		return m
	}
	a, b := create("finding", "Widevine is on master"), create("finding", "Widevine is on target_sdk_update")

	// The old way is refused with a pointer to the new one.
	f.mustDo(http.MethodPost, base+"/"+a.ID+"/status", owner, []byte(fmt.Sprintf(`{"superseded_by":%q}`, b.ID)), http.StatusBadRequest, "supersede via status")
	f.mustDo(http.MethodPost, base+"/"+a.ID+"/supersede", owner, []byte(fmt.Sprintf(`{"by":%q}`, b.ID)), http.StatusBadRequest, "no reason")
	f.mustDo(http.MethodPost, base+"/"+a.ID+"/supersede", reader, []byte(fmt.Sprintf(`{"by":%q,"reason":"x"}`, b.ID)), http.StatusForbidden, "a reader superseding")

	var sp supersessionBody
	mustJSON(t, f.mustDo(http.MethodPost, base+"/"+a.ID+"/supersede", owner, []byte(fmt.Sprintf(`{"by":%q,"reason":"the branch moved"}`, b.ID)),
		http.StatusCreated, "supersede a fact"), &sp)
	if sp.Status != "accepted" || sp.Reason != "the branch moved" || sp.Old != a.ID || sp.New != b.ID || sp.DecidedAt == "" {
		t.Fatalf("supersession %+v", sp)
	}
	f.mustDo(http.MethodPost, base+"/"+a.ID+"/supersede", owner, []byte(fmt.Sprintf(`{"by":%q,"reason":"again"}`, b.ID)), http.StatusConflict, "the same pair twice")
	f.mustDo(http.MethodPost, base+"/"+a.ID+"/status", owner, []byte(`{"status":"active"}`), http.StatusBadRequest, "reactivating a superseded memory")

	// A decision, replaced through a token: proposed; the person decides.
	d1, d2 := create("decision", "Use MySQL"), create("decision", "Use Postgres")
	sp = supersessionBody{} // omitempty fields must not carry over from the last answer
	mustJSON(t, f.mustDo(http.MethodPost, base+"/"+d1.ID+"/supersede", owner, []byte(fmt.Sprintf(`{"by":%q,"reason":"JSON operators"}`, d2.ID)),
		http.StatusCreated, "propose"), &sp)
	if sp.Status != "proposed" || sp.DecidedAt != "" {
		t.Fatalf("proposal %+v", sp)
	}
	var still memoryBody
	mustJSON(t, f.mustDo(http.MethodGet, base+"/"+d1.ID, owner, nil, http.StatusOK, "get proposed"), &still)
	if still.Status != "active" {
		t.Errorf("a proposal took effect: %+v", still)
	}
	f.mustDo(http.MethodPost, base+"/supersessions/"+sp.ID+"/accept", owner, nil, http.StatusForbidden, "accept with a token")
	// Nor from a session exchanged for the token (docs/adr/0046).
	if r := f.cookieDo(http.MethodPost, base+"/supersessions/"+sp.ID+"/accept", f.signInWithToken(owner), ""); r.status != http.StatusForbidden || !strings.Contains(r.body, "needs_person") {
		t.Errorf("accept from a token session: %d %s", r.status, r.body)
	}
	cookie := f.signIn(owner)
	if r := f.cookieDo(http.MethodPost, base+"/supersessions/"+sp.ID+"/accept", cookie, `{"note":"agreed"}`); r.status != http.StatusOK {
		t.Fatalf("accept in the interface: %d %s", r.status, r.body)
	}
	if r := f.cookieDo(http.MethodPost, base+"/supersessions/"+sp.ID+"/reject", cookie, ""); r.status != http.StatusConflict {
		t.Errorf("deciding twice: %d %s", r.status, r.body)
	}
	mustJSON(t, f.mustDo(http.MethodGet, base+"/"+d1.ID, owner, nil, http.StatusOK, "get accepted"), &still)
	if still.Status != "superseded" || still.SupersededBy != d2.ID {
		t.Errorf("accepted, but %+v", still)
	}

	// The lineage and the versions read back, for a reader too.
	var lin struct {
		Memories []struct {
			ID, Title, Status string
		} `json:"memories"`
		Links  []supersessionBody `json:"links"`
		People map[string]struct {
			Name string `json:"name"`
		} `json:"people"`
	}
	mustJSON(t, f.mustDo(http.MethodGet, base+"/"+d2.ID+"/lineage", reader, nil, http.StatusOK, "lineage"), &lin)
	if len(lin.Memories) != 2 || len(lin.Links) != 1 || lin.Links[0].Reason != "JSON operators" || lin.Links[0].Note != "agreed" ||
		lin.People[lin.Links[0].DecidedBy].Name == "" {
		t.Errorf("lineage %+v", lin)
	}
	f.mustDo(http.MethodPatch, base+"/"+b.ID, owner, []byte(`{"expected_version":1,"title":"Widevine lives on target_sdk_update"}`), http.StatusOK, "edit")
	var versions struct {
		Items []struct {
			Version   int    `json:"version"`
			Current   bool   `json:"current"`
			Title     string `json:"title"`
			WrittenBy string `json:"written_by"`
		} `json:"items"`
	}
	mustJSON(t, f.mustDo(http.MethodGet, base+"/"+b.ID+"/versions", reader, nil, http.StatusOK, "versions"), &versions)
	if len(versions.Items) != 2 || !versions.Items[0].Current || versions.Items[1].Title != "Widevine is on target_sdk_update" ||
		versions.Items[1].WrittenBy != f.principalIDOf(owner) {
		t.Errorf("versions %+v", versions.Items)
	}
	outsider := f.newUserWithToken("lin-outsider@example.test")
	resp := f.do(http.MethodGet, base+"/"+b.ID+"/versions", outsider, nil)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusForbidden {
		t.Errorf("outsider versions: %d", resp.StatusCode)
	}
}
