package api_test

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/pkg/sdk"
)

// callSpec is one concrete request for an operation of the API.
type callSpec struct{ method, path, body string }

// withMaterial queues a proposal (from an mcp:* source) and opens a
// discrepancy, and returns their ids: the material the id-taking operations
// need to be called for real.
func (e *env) withMaterial(t testing.TB) (proposalID, discrepancyID int64) {
	t.Helper()
	b := userBatch("", func(b *sdk.Batch) { b.Object("n", "device").Identify("name", "srv-02").Set("role", "server") })
	r := e.do("POST", "/api/v1/batches", tokMCP, batchJSON(t, b))
	wantStatus(t, r, 202)
	var sub struct {
		Result struct {
			ProposalID int64 `json:"proposal_id"`
		} `json:"result"`
	}
	r.json(t, &sub)
	b = userBatch("", func(b *sdk.Batch) { b.Object("x", "device").Identify(sdk.IDKey, e.ids["sw"]).Set("os_version", "9.9") })
	wantStatus(t, e.do("POST", "/api/v1/batches", tokProposer, batchJSON(t, b)), 200)
	d := e.page("/api/v1/discrepancies?status=open", tokReader)
	if d.Total < 1 {
		t.Fatal("no discrepancy was opened")
	}
	var first struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(d.Items[0], &first); err != nil {
		t.Fatal(err)
	}
	return sub.Result.ProposalID, first.ID
}

// calls maps every operationId of the API to a request that reaches it with
// valid parameters. Tests that walk the OpenAPI document use it, and fail on
// an operation that has no entry.
func (e *env) calls(t testing.TB, proposalID, discrepancyID int64) map[string]callSpec {
	sw := e.ids["sw"]
	pid, did := strconv.FormatInt(proposalID, 10), strconv.FormatInt(discrepancyID, 10)
	newBatch := func(name string) string {
		return batchJSON(t, userBatch("", func(b *sdk.Batch) {
			b.Object("n", "device").Identify("name", name).Set("role", "server")
		}))
	}
	return map[string]callSpec{
		"getHealthz":              {"GET", "/api/v1/healthz", ""},
		"getThemes":               {"GET", "/api/v1/ui/themes", ""},
		"uploadTheme":             {"POST", "/api/v1/ui/themes", "PK-not-read-by-the-fake"},
		"activateTheme":           {"PUT", "/api/v1/ui/themes/active", `{"builtin":"flat"}`},
		"resetTheme":              {"DELETE", "/api/v1/ui/themes/active", ""},
		"deleteTheme":             {"DELETE", "/api/v1/ui/themes/" + strings.Repeat("a", 64), ""},
		"getReadyz":               {"GET", "/api/v1/readyz", ""},
		"getOpenAPI":              {"GET", "/api/v1/openapi.json", ""},
		"getCollectionHealth":     {"GET", "/api/v1/health/collection", ""},
		"getMe":                   {"GET", "/api/v1/me", ""},
		"listCollectors":          {"GET", "/api/v1/collectors", ""},
		"getCollector":            {"GET", "/api/v1/collectors/acme", ""},
		"listCollectorInstances":  {"GET", "/api/v1/collectors/acme/instances", ""},
		"getCollectorInstance":    {"GET", "/api/v1/collectors/acme/instances/sw-1", ""},
		"getSchema":               {"GET", "/api/v1/schema", ""},
		"getSchemaType":           {"GET", "/api/v1/schema/types/device", ""},
		"listObjects":             {"GET", "/api/v1/objects?type=device", ""},
		"listRelations":           {"GET", "/api/v1/relations?type=cabled_to", ""},
		"getLiveTopology":         {"GET", "/api/v1/topology/live", ""},
		"getObject":               {"GET", "/api/v1/objects/" + sw, ""},
		"getObjectProvenance":     {"GET", "/api/v1/objects/" + sw + "/provenance", ""},
		"getObjectFaces":          {"GET", "/api/v1/objects/" + sw + "/faces", ""},
		"getDeviceTypeCandidates": {"GET", "/api/v1/objects/" + sw + "/device-type-candidates", ""},
		"getObjectAirflow":        {"GET", "/api/v1/objects/" + sw + "/airflow", ""},
		"getObjectHistory":        {"GET", "/api/v1/objects/" + sw + "/history?key=os_version", ""},
		"getObjectSeries":         {"GET", "/api/v1/objects/" + sw + "/series?key=power_w", ""},
		"getObjectSeriesKeys":     {"GET", "/api/v1/objects/" + sw + "/series/keys", ""},
		"getObjectRelations":      {"GET", "/api/v1/objects/" + sw + "/relations", ""},
		"getObjectTimeline":       {"GET", "/api/v1/objects/" + sw + "/timeline", ""},
		"getRackContents":         {"GET", "/api/v1/racks/" + e.ids["rack-p"] + "/contents", ""},
		"getTopologyMap":          {"GET", "/api/v1/topology/map?level=global", ""},
		"getApplicationMap":       {"GET", "/api/v1/applications/map", ""},
		"getImpact":               {"GET", "/api/v1/impact?objects=" + sw, ""},
		"getRackRemoved":          {"GET", "/api/v1/racks/" + e.ids["rack-p"] + "/removed", ""},
		"getPlacementHistory":     {"GET", "/api/v1/objects/" + e.ids["sw"] + "/placement-history", ""},
		"getDeviceTypeImage":      {"GET", "/api/v1/device-types/acme-sw48/front", ""},
		"search":                  {"GET", "/api/v1/search?q=sw-a1", ""},
		"whoHad":                  {"GET", "/api/v1/whohad?key=mgmt_ip&value=192.0.2.10", ""},
		"listChanges":             {"GET", "/api/v1/changes?from=2026-01-01T00:00:00Z", ""},
		"submitBatch":             {"POST", "/api/v1/batches", newBatch("srv-10")},
		"previewBatch":            {"POST", "/api/v1/batches/preview", newBatch("srv-11")},
		"listProposals":           {"GET", "/api/v1/proposals", ""},
		"getProposal":             {"GET", "/api/v1/proposals/" + pid, ""},
		"approveProposal":         {"POST", "/api/v1/proposals/" + pid + "/approve", ""},
		"rejectProposal":          {"POST", "/api/v1/proposals/" + pid + "/reject", ""},
		"listDiscrepancies":       {"GET", "/api/v1/discrepancies", ""},
		"acceptDiscrepancy":       {"POST", "/api/v1/discrepancies/" + did + "/accept", ""},
		"listSavedQueries":        {"GET", "/api/v1/saved-queries", ""},
		"createSavedQuery":        {"POST", "/api/v1/saved-queries", `{"name":"sw","query":"role:switch"}`},
		"getSavedQuery":           {"GET", "/api/v1/saved-queries/sw", ""},
		"deleteSavedQuery":        {"DELETE", "/api/v1/saved-queries/sw", ""},
		"listDeskTypes":           {"GET", "/api/v1/desk/types", ""},
		"getDeskType":             {"GET", "/api/v1/desk/types/x", ""},
		"listDeskFieldOptions":    {"GET", "/api/v1/desk/types/x/fields/pc/options", ""},
		"searchDeskPeople":        {"GET", "/api/v1/desk/people?type=x&q=ali", ""},
		"previewDeskTicket":       {"POST", "/api/v1/desk/tickets/preview", `{"type":"x","answers":{}}`},
		"createDeskTicket":        {"POST", "/api/v1/desk/tickets", `{"type":"x","answers":{}}`},
		"listDeskTickets":         {"GET", "/api/v1/desk/tickets", ""},
		"getDeskTicket":           {"GET", "/api/v1/desk/tickets/REQ-000001", ""},
		"addDeskComment":          {"POST", "/api/v1/desk/tickets/REQ-000001/comments", `{"body":"x"}`},
		"cancelDeskTicket":        {"POST", "/api/v1/desk/tickets/REQ-000001/cancel", ""},
		"listDeskApprovals":       {"GET", "/api/v1/desk/approvals", ""},
		"decideDeskApproval":      {"POST", "/api/v1/desk/tickets/REQ-000001/approvals/00000000-0000-4000-8000-000000000001/decision", `{"verdict":"approve"}`},
		"listDeskTasks":           {"GET", "/api/v1/desk/tasks", ""},
		"getDeskHandoff":          {"GET", "/api/v1/desk/tickets/REQ-000001/tasks/00000000-0000-4000-8000-000000000001/handoff", ""},
		"sendDeskTask":            {"POST", "/api/v1/desk/tickets/REQ-000001/tasks/00000000-0000-4000-8000-000000000001/send", `{"digest":"x"}`},
		"setDeskTaskReference":    {"PUT", "/api/v1/desk/tickets/REQ-000001/tasks/00000000-0000-4000-8000-000000000001/reference", `{"reference":"1"}`},
		"completeDeskTask":        {"POST", "/api/v1/desk/tickets/REQ-000001/tasks/00000000-0000-4000-8000-000000000001/complete", `{}`},
		"reopenDeskTicket":        {"POST", "/api/v1/desk/tickets/REQ-000001/reopen", `{}`},
		"resolveDeskTicket":       {"POST", "/api/v1/desk/tickets/REQ-000001/resolve", `{}`},
		"getDeskDefinitions":      {"GET", "/api/v1/desk/admin/definitions", ""},
		"reloadDeskDefinitions":   {"POST", "/api/v1/desk/admin/definitions/reload", ""},
		"reassignDeskApproval":    {"POST", "/api/v1/desk/admin/tickets/REQ-000001/approvals/00000000-0000-4000-8000-000000000001/reassign", `{"group":"x","reason":"y"}`},
		"listDeskIdentities":      {"GET", "/api/v1/desk/admin/identities", ""},
		"confirmDeskIdentity":     {"POST", "/api/v1/desk/admin/identities/confirm", `{"subject":"x","email":"x@example.com"}`},
	}
}

// grantOnly and grantAllBut add principals to the authorizer: one that holds a
// single action, one that holds every action but one.
func (e *env) grantOnly(action string) string {
	tok := "t-only-" + action
	e.auth.Tokens[tok] = api.Grant{Principal: api.Principal{Subject: "only-" + action, Kind: api.KindUser}, Actions: []string{action}}
	return tok
}

func (e *env) grantAllBut(action string) string {
	var acts []string
	for _, a := range []string{api.ActionRead, api.ActionPropose, api.ActionApprove, api.ActionAdmin} {
		if a != action {
			acts = append(acts, a)
		}
	}
	tok := "t-but-" + action
	e.auth.Tokens[tok] = api.Grant{Principal: api.Principal{Subject: "but-" + action, Kind: api.KindUser}, Actions: acts}
	return tok
}
