package registry

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"strconv"
	"strings"
	"testing"
)

const snapshotID = "snap_0123456789abcdef0123456789abcdef"

func signedCursor(t *testing.T, server *Signer, prefix string, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(server.key, append([]byte(prefix), raw...))
	return base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(sig)
}
func boardCursor() leaderboardCursor {
	return leaderboardCursor{Version: 3, Kind: "rows", View: "claimed", FromPeriod: "2026-01", ThroughPeriod: "2026-03", AfterWeight: new(int64(0)), AfterID: "row", SnapshotID: snapshotID, ThroughLedgerIndex: new(int64(1)), ThroughAuditIndex: new(int64(1)), ThroughReviewIndex: new(int64), ThroughEligibilityIndex: new(int64), ThroughTransferEventIndex: new(int64), LedgerHeadHash: hash, AuditHeadHash: hash, ReviewHeadHash: p.ZeroHash, EligibilityHeadHash: p.ZeroHash, TransferEventHeadHash: p.ZeroHash, CreatedAt: stamp}
}
func boardValue(t *testing.T, s *Signer, c leaderboardCursor) string {
	return signedCursor(t, s, "myscoutee-registry-leaderboard-cursor-v"+strconv.Itoa(c.Version)+"\n", c)
}
func boardSnapshot(server *Signer) p.LeaderboardSnapshotDto {
	s := p.LeaderboardSnapshotDto{SnapshotID: snapshotID, FormulaVersion: p.LeaderboardFormulaVersion, RulesetVersion: p.LeaderboardRulesetVersion, ThroughPeriod: "2026-03", ThroughLedgerIndex: 1, ThroughAuditIndex: 1, LedgerHeadHash: hash, AuditHeadHash: hash, ReviewHeadHash: p.ZeroHash, EligibilityHeadHash: p.ZeroHash, TransferEventHeadHash: p.ZeroHash, FounderUnitsNumerator: "0", FounderUnitsDenominator: "1", FounderShareNumerator: "0", FounderShareDenominator: "1", MeasuredWeightNumerator: "0", MeasuredWeightDenominator: "1", ClaimedWeightNumerator: "0", ClaimedWeightDenominator: "1", CreatedAt: stamp, RegistryScope: scope, RegistryKeyID: keyID(server)}
	s.SnapshotHash = p.Digest(p.LeaderboardSnapshotHashMessage(s))
	s.Signature = server.Sign(p.LeaderboardSnapshotMessage(s))
	return s
}
func TestLeaderboardCursor(t *testing.T) {
	n, server := registryNetwork(t)
	valid := boardCursor()
	for _, raw := range []string{"abc", strings.Repeat("x", 4096) + ".a", ".a", "a.", "%.eA", "eA.%", "eA\n.eA", "eA.eA\n", "eA.eA", "eA." + strings.Repeat("A", 86), signedCursor(t, server, "", map[string]string{"extra": "x"}), signedCursor(t, server, "", valid)} {
		if _, err := n.verifyCursor(raw, "claimed", ""); err != ErrInput {
			t.Fatal(raw)
		}
	}
	for i, change := range []func(*leaderboardCursor){
		func(v *leaderboardCursor) { v.Version = 1 },
		func(v *leaderboardCursor) { v.Version = 2 },
		func(v *leaderboardCursor) { v.Version = 2; v.ThroughTransferEventIndex = nil },
		func(v *leaderboardCursor) { v.Kind = "" },
		func(v *leaderboardCursor) { v.View = "" },
		func(v *leaderboardCursor) { v.GroupID = groupID },
		func(v *leaderboardCursor) { v.AfterWeight = nil },
		func(v *leaderboardCursor) { v.AfterWeight = new(int64(-1)) },
		func(v *leaderboardCursor) { v.AfterID = " " },
		func(v *leaderboardCursor) { v.SnapshotID = "" },
		func(v *leaderboardCursor) { v.FromPeriod = "" },
		func(v *leaderboardCursor) { v.ThroughPeriod = "" },
		func(v *leaderboardCursor) { v.ThroughLedgerIndex = nil },
		func(v *leaderboardCursor) { v.ThroughAuditIndex = nil },
		func(v *leaderboardCursor) { v.ThroughReviewIndex = nil },
		func(v *leaderboardCursor) { v.ThroughEligibilityIndex = nil },
		func(v *leaderboardCursor) { v.ThroughTransferEventIndex = nil },
		func(v *leaderboardCursor) { v.ThroughLedgerIndex = new(int64(-1)) },
		func(v *leaderboardCursor) { v.ThroughAuditIndex = new(int64(-1)) },
		func(v *leaderboardCursor) { v.LedgerHeadHash = "" },
		func(v *leaderboardCursor) { v.AuditHeadHash = "" },
		func(v *leaderboardCursor) { v.ReviewHeadHash = hash },
		func(v *leaderboardCursor) { v.ThroughEligibilityIndex = new(int64(-1)) },
		func(v *leaderboardCursor) { v.TransferEventHeadHash = "" },
		func(v *leaderboardCursor) { v.CreatedAt = "" },
	} {
		v := valid
		change(&v)
		if _, err := n.verifyCursor(boardValue(t, server, v), "claimed", ""); err != ErrInput {
			t.Fatal(i)
		}
	}

	valid.Version = 2
	valid.ThroughTransferEventIndex = nil
	valid.TransferEventHeadHash = ""
	if c, err := n.verifyCursor(boardValue(t, server, valid), "claimed", ""); err != nil || !c.matches(boardSnapshot(server)) {
		t.Fatal(c, err)
	}
	valid = boardCursor()
	valid.Kind = "deployments"
	valid.GroupID = groupID
	if _, err := n.verifyCursor(boardValue(t, server, valid), "claimed", groupID); err != nil {
		t.Fatal(err)
	}
}
func TestSnapshotValidation(t *testing.T) {
	n, s := registryNetwork(t)
	valid := boardSnapshot(s)
	c := boardCursor()
	for i, change := range []func(*p.LeaderboardSnapshotDto){
		func(v *p.LeaderboardSnapshotDto) { v.SnapshotID = "" },
		func(v *p.LeaderboardSnapshotDto) { v.FormulaVersion = "" },
		func(v *p.LeaderboardSnapshotDto) { v.RulesetVersion = "" },
		func(v *p.LeaderboardSnapshotDto) { v.ThroughPeriod = "" },
		func(v *p.LeaderboardSnapshotDto) { v.ThroughLedgerIndex = -1 },
		func(v *p.LeaderboardSnapshotDto) { v.ThroughAuditIndex = -1 },
		func(v *p.LeaderboardSnapshotDto) { v.LedgerHeadHash = "" },
		func(v *p.LeaderboardSnapshotDto) { v.AuditHeadHash = "" },
		func(v *p.LeaderboardSnapshotDto) { v.ReviewHeadHash = hash },
		func(v *p.LeaderboardSnapshotDto) { v.EligibilityHeadHash = hash },
		func(v *p.LeaderboardSnapshotDto) { v.TransferEventHeadHash = hash },
		func(v *p.LeaderboardSnapshotDto) { v.FounderUnitsNumerator = "" },
		func(v *p.LeaderboardSnapshotDto) { v.FounderShareNumerator = "" },
		func(v *p.LeaderboardSnapshotDto) { v.MeasuredWeightDenominator = "" },
		func(v *p.LeaderboardSnapshotDto) { v.ClaimedWeightDenominator = "" },
		func(v *p.LeaderboardSnapshotDto) { v.CreatedAt = "" },
		func(v *p.LeaderboardSnapshotDto) { v.RegistryScope = "" },
		func(v *p.LeaderboardSnapshotDto) { v.RegistryKeyID = "" },
		func(v *p.LeaderboardSnapshotDto) { v.SnapshotHash = "" },
		func(v *p.LeaderboardSnapshotDto) { v.Signature = "" },
	} {
		v := valid
		change(&v)
		if n.verifySnapshot(v) {
			t.Fatal(i)
		}
	}

	for i, change := range []func(*p.LeaderboardSnapshotDto){
		func(v *p.LeaderboardSnapshotDto) { v.SnapshotID = "" },
		func(v *p.LeaderboardSnapshotDto) { v.ThroughPeriod = "" },
		func(v *p.LeaderboardSnapshotDto) { v.ThroughLedgerIndex = 2 },
		func(v *p.LeaderboardSnapshotDto) { v.ThroughAuditIndex = 2 },
		func(v *p.LeaderboardSnapshotDto) { v.ThroughReviewIndex = 2 },
		func(v *p.LeaderboardSnapshotDto) { v.ThroughEligibilityIndex = 2 },
		func(v *p.LeaderboardSnapshotDto) { v.ThroughTransferEventIndex = 2 },
		func(v *p.LeaderboardSnapshotDto) { v.LedgerHeadHash = "" },
		func(v *p.LeaderboardSnapshotDto) { v.AuditHeadHash = "" },
		func(v *p.LeaderboardSnapshotDto) { v.ReviewHeadHash = "" },
		func(v *p.LeaderboardSnapshotDto) { v.EligibilityHeadHash = "" },
		func(v *p.LeaderboardSnapshotDto) { v.TransferEventHeadHash = "" },
		func(v *p.LeaderboardSnapshotDto) { v.CreatedAt = "" },
	} {
		v := valid
		change(&v)
		if c.matches(v) {
			t.Fatal(i)
		}
	}

	if new(snapshot).UnmarshalJSON([]byte("?")) != ErrProtocol {
		t.Fatal("invalid")
	}
	for _, key := range []string{"ledger", "audit", "review", "eligibility", "transfer_event"} {
		fields := map[string]int{}
		for _, name := range []string{"ledger", "audit", "review", "eligibility", "transfer_event"} {
			if key != name {
				fields["through_"+name+"_index"] = 0
			}
		}
		raw, _ := json.Marshal(fields)
		if new(snapshot).UnmarshalJSON(raw) != ErrProtocol {
			t.Fatal(key)
		}
	}
}
func TestDeploymentLeaderboard(t *testing.T) {
	n, s := registryNetwork(t)
	ctx := t.Context()
	q := LeaderboardQuery{Group: groupID}
	if _, err := n.Leaderboard(ctx, q); err == nil {
		t.Fatal("unavailable")
	}
	valid := p.LeaderboardDeploymentDto{DeploymentID: depID, GroupID: groupID, ClaimState: "approved", MembershipState: "active", EligibilityStatus: "suspended", WeightNumerator: "1", WeightDenominator: "2", ShareNumerator: "1", ShareDenominator: "2"}
	get := func(group string, items []p.LeaderboardDeploymentDto) error {
		n.http.Transport = response(map[string]any{"group_id": group, "items": items, "snapshot": boardSnapshot(s)})
		_, err := n.Leaderboard(ctx, q)
		return err
	}
	if get("", nil) != ErrProtocol || get(groupID, nil) != ErrProtocol || get(groupID, []p.LeaderboardDeploymentDto{valid}) != nil {
		t.Fatal("group")
	}
	for i, change := range []func(*p.LeaderboardDeploymentDto){
		func(v *p.LeaderboardDeploymentDto) { v.DeploymentID = "" },
		func(v *p.LeaderboardDeploymentDto) { v.GroupID = "" },
		func(v *p.LeaderboardDeploymentDto) { v.ClaimState = "" },
		func(v *p.LeaderboardDeploymentDto) { v.MembershipState = "" },
		func(v *p.LeaderboardDeploymentDto) { v.EligibilityStatus = "bad" },
		func(v *p.LeaderboardDeploymentDto) { v.WeightNumerator = "" },
		func(v *p.LeaderboardDeploymentDto) { v.ShareNumerator = "" },
	} {
		v := valid
		change(&v)
		if get(groupID, []p.LeaderboardDeploymentDto{v}) != ErrProtocol {
			t.Fatal(i)
		}
	}

	if !validEligibility("founder", "", "active") || !validEligibility("unclaimed", "", "inactive") || !validEligibility("", "claimed", "active") || !validEligibility("", "approved", "active") || !validEligibility("", "other", "inactive") {
		t.Fatal("eligibility")
	}
	for _, status := range []string{"suspended", "inactive", "partially-suspended"} {
		if !validEligibility("claimed", "", status) {
			t.Fatal(status)
		}
	}
}
func TestLeaderboardPages(t *testing.T) {
	n, s := registryNetwork(t)
	ctx := t.Context()
	for _, q := range []LeaderboardQuery{{Group: "bad"}, {View: "bad"}, {ThroughPeriod: "x"}, {Limit: new(int32(0))}, {Limit: new(int32(101))}, {Cursor: "bad"}} {
		if _, err := n.Leaderboard(ctx, q); err != ErrInput {
			t.Fatal(q, err)
		}
	}
	if _, err := n.Leaderboard(ctx, LeaderboardQuery{View: "unclaimed"}); err == nil || err == ErrInput {
		t.Fatal(err)
	}
	if _, err := n.Leaderboard(ctx, LeaderboardQuery{View: "founder"}); err == nil {
		t.Fatal("unavailable")
	}
	snap := boardSnapshot(s)
	valid := p.LeaderboardRowDto{RowID: "row", View: "claimed", Label: "Operator", ClaimState: "claimed", EligibilityStatus: "active", WeightNumerator: "1", WeightDenominator: "2", ShareNumerator: "1", ShareDenominator: "2", DeploymentCount: 2}
	cursor := boardValue(t, s, boardCursor())
	q := LeaderboardQuery{ThroughPeriod: snap.ThroughPeriod, Limit: new(int32(10)), Cursor: cursor}
	out := map[string]any{"snapshot": snap, "next_cursor": cursor}
	get := func() error { n.http.Transport = response(out); _, err := n.Leaderboard(ctx, q); return err }
	if get() != ErrProtocol {
		t.Fatal("missing view")
	}
	out["view"] = "claimed"
	if get() != ErrProtocol {
		t.Fatal("missing items")
	}
	out["items"] = []any{map[string]any{"row_id": "row", "view": "claimed", "label": "A", "claim_state": "claimed", "eligibility_status": "active"}}
	if get() != ErrProtocol {
		t.Fatal("missing count")
	}
	for i, change := range []func(*p.LeaderboardRowDto){
		func(v *p.LeaderboardRowDto) { v.View = "" },
		func(v *p.LeaderboardRowDto) { v.RowID = "" },
		func(v *p.LeaderboardRowDto) { v.Label = "" },
		func(v *p.LeaderboardRowDto) { v.AvatarURL = "\n" },
		func(v *p.LeaderboardRowDto) { v.ClaimState = "" },
		func(v *p.LeaderboardRowDto) { v.EligibilityStatus = "" },
		func(v *p.LeaderboardRowDto) { v.DeploymentCount = -1 },
		func(v *p.LeaderboardRowDto) { v.GroupID = "bad" },
		func(v *p.LeaderboardRowDto) { v.WeightNumerator = "" },
		func(v *p.LeaderboardRowDto) { v.ShareNumerator = "" },
	} {
		v := valid
		change(&v)
		out["items"] = []p.LeaderboardRowDto{v}
		if get() != ErrProtocol {
			t.Fatal(i)
		}
	}

	valid.GroupID = groupID
	out["items"] = []p.LeaderboardRowDto{valid}
	n.http.Transport = response(out)
	if page, err := n.Leaderboard(ctx, q); err != nil || len(page.Rows) != 1 || page.Rows[0].DeploymentCount != 2 || page.Next != cursor {
		t.Fatal(page, err)
	}
	bad := boardCursor()
	bad.ThroughPeriod = "2026-02"
	for _, next := range []string{"invalid", boardValue(t, s, bad)} {
		out["next_cursor"] = next
		if get() != ErrProtocol {
			t.Fatal(next)
		}
	}
	out["next_cursor"] = ""
	q.Cursor = boardValue(t, s, bad)
	if get() != ErrProtocol {
		t.Fatal("mismatch")
	}
	snap.Signature = ""
	out["snapshot"] = snap
	if get() != ErrProtocol {
		t.Fatal("signature")
	}
}
