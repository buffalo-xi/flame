package sharedassets

import (
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"
)

// The one-shot share state machine: writing an offer fixes visibility to the target tenant, the
// first claim delists the snapshot, a failed install restores it, and a second claim is refused.
// Skipped unless FLAME_TEST_DSN is set (see repository_db_test.go).

func sampleOffer(asset *Asset, targetSchema, targetUserID, targetUserName string) *Offer {
	users := []OfferTargetUser{}
	if targetUserID != "" {
		users = append(users, OfferTargetUser{ID: targetUserID, Name: targetUserName})
	}
	return &Offer{
		ID:           uuid.NewString(),
		AssetID:      asset.ID,
		Build:        asset.Build,
		SourceSchema: asset.SourceSchema,
		TargetSchema: targetSchema,
		TargetUsers:  users,
		Note:         "for you",
	}
}

func TestTargetedOfferClaimLifecycle(t *testing.T) {
	setupMarketDrill(t)

	asset := sampleListing("Targeted Skill", "t0")
	asset.Status = StatusListed
	offer := sampleOffer(asset, "t1", "", "")
	if err := SaveListingWithOffer(asset, offer, false); err != nil {
		t.Fatalf("failed to save a targeted listing: %v", err)
	}

	// Visibility is allowlist = [t1]: t1 sees it (listed), t0/t2 do not.
	if seen, _ := List(Filter{VisibleTo: "t1", Status: StatusListed}); len(seen) != 1 {
		t.Fatalf("the target tenant should see the offered asset, got %d", len(seen))
	}
	if seen, _ := List(Filter{VisibleTo: "t2", Status: StatusListed}); len(seen) != 0 {
		t.Fatalf("a non-target tenant must not see the offered asset, got %d", len(seen))
	}
	if list, _ := OffersForTarget("t1", ""); len(list) != 1 || list[0].ID != offer.ID {
		t.Fatalf("the target tenant should list the offer: %+v", list)
	}
	if list, _ := OffersForTarget("t2", ""); len(list) != 0 {
		t.Fatalf("another tenant must not list the offer: %+v", list)
	}

	// A claim from the wrong tenant is refused and leaves the offer untouched.
	if _, err := ClaimOffer(asset.ID, asset.Build, "t2", "", ""); !errors.Is(err, ErrOfferNotForTenant) {
		t.Fatalf("claim from a non-target tenant: got %v, want ErrOfferNotForTenant", err)
	}

	// First claim wins and delists the snapshot.
	claimed, err := ClaimOffer(asset.ID, asset.Build, "t1", "", "Alice")
	if err != nil || claimed == nil {
		t.Fatalf("first claim failed: offer=%v err=%v", claimed, err)
	}
	if !claimed.ClaimedAt.Valid || claimed.ClaimedByName != "Alice" {
		t.Fatalf("claimed offer is not marked: %+v", claimed)
	}
	row, _ := Get(asset.ID)
	if row == nil || row.Status != StatusDelisted {
		t.Fatalf("a claimed offer must delist the asset: %+v", row)
	}

	// A second claim is refused.
	if _, err := ClaimOffer(asset.ID, asset.Build, "t1", "", "Bob"); !errors.Is(err, ErrOfferClaimed) {
		t.Fatalf("second claim: got %v, want ErrOfferClaimed", err)
	}

	// A failed install restores the offer and the listing.
	if err := RestoreOffer(offer.ID, asset.ID, asset.Build); err != nil {
		t.Fatalf("restore failed: %v", err)
	}
	row, _ = Get(asset.ID)
	if row == nil || row.Status != StatusListed {
		t.Fatalf("restore must return the asset to listed: %+v", row)
	}
	restored, _ := GetOffer(offer.ID)
	if restored == nil || restored.ClaimedAt.Valid {
		t.Fatalf("restore must clear the claim: %+v", restored)
	}

	// Claiming again works after the restore.
	if again, err := ClaimOffer(asset.ID, asset.Build, "t1", "", "Bob"); err != nil || again == nil {
		t.Fatalf("claim after restore failed: offer=%v err=%v", again, err)
	}
}

func TestTargetedOfferMultipleNotifiedUsers(t *testing.T) {
	setupMarketDrill(t)

	asset := sampleListing("Multi Notify Skill", "t0")
	asset.Status = StatusListed
	alice, bob, carol := uuid.NewString(), uuid.NewString(), uuid.NewString()
	offer := sampleOffer(asset, "t1", "", "")
	offer.TargetUsers = []OfferTargetUser{{ID: alice, Name: "Alice"}, {ID: bob, Name: "Bob"}}
	if err := SaveListingWithOffer(asset, offer, false); err != nil {
		t.Fatalf("failed to save a multi-recipient offer: %v", err)
	}

	saved, _ := GetOffer(offer.ID)
	if saved == nil || len(saved.TargetUsers) != 2 || saved.TargetUsers[0].Name != "Alice" || saved.TargetUsers[1].ID != bob {
		t.Fatalf("target_users round trip failed: %+v", saved)
	}
	for _, uid := range []string{alice, bob} {
		if list, _ := OffersForTarget("t1", uid); len(list) != 1 {
			t.Fatalf("notified user %s should see the offer: %+v", uid, list)
		}
	}
	if list, _ := OffersForTarget("t1", carol); len(list) != 0 {
		t.Fatalf("an unnotified user must not see the offer in the inbox: %+v", list)
	}

	if ok, _ := MarkOfferRead(offer.ID, "t1", bob); !ok {
		t.Fatalf("notified user Bob should be able to mark it read")
	}
	if ok, _ := MarkOfferRead(offer.ID, "t1", carol); ok {
		t.Fatalf("unnotified user Carol must not mark it read")
	}
	if _, err := DismissOffer(offer.ID, "t1", carol, "Carol"); !errors.Is(err, ErrOfferNotForTenant) {
		t.Fatalf("unnotified user dismiss: got %v, want ErrOfferNotForTenant", err)
	}
	if state, err := DismissOffer(offer.ID, "t1", alice, "Alice"); err != nil || state != OfferStateDismissed {
		t.Fatalf("notified user Alice should be able to dismiss: state=%q err=%v", state, err)
	}
}

func TestActiveTenantsForTargetPicker(t *testing.T) {
	drill := setupMarketDrill(t)
	if _, err := drill.conn.Exec(`UPDATE ` + drill.schema + `.tenants SET display_name = 'Tenant One Name' WHERE schema_name = 't1'`); err != nil {
		t.Fatalf("failed to set display name: %v", err)
	}
	if _, err := drill.conn.Exec(`INSERT INTO ` + drill.schema + `.tenants (schema_name, display_name, status) VALUES ('t2', 'Suspended', 'suspended'), ('t3', '', 'active')`); err != nil {
		t.Fatalf("failed to seed tenants: %v", err)
	}

	list, err := ActiveTenants("t0")
	if err != nil {
		t.Fatalf("ActiveTenants failed: %v", err)
	}
	// t1 (active, named) and t3 (active, no display name); t0 excluded, t2 inactive.
	if len(list) != 2 || list[0].Schema != "t1" || list[0].DisplayName != "Tenant One Name" || list[1].Schema != "t3" {
		t.Fatalf("unexpected target tenants: %+v", list)
	}
}

func TestDelistListingOrdinarySnapshot(t *testing.T) {
	setupMarketDrill(t)

	asset := sampleListing("Ordinary Skill", "t0")
	asset.Status = StatusListed
	if err := Insert(asset); err != nil {
		t.Fatalf("failed to insert a listed asset: %v", err)
	}
	// Keep an install record around: delisting must leave it alone.
	if err := RecordInstall(asset.ID, "t1", asset.Build, asset.Name, uuid.NewString(), "", "installer", ""); err != nil {
		t.Fatalf("failed to record an install: %v", err)
	}

	if err := DelistListing(asset.ID, asset.Build); err != nil {
		t.Fatalf("delist ordinary listing failed: %v", err)
	}
	row, _ := Get(asset.ID)
	if row == nil || row.Status != StatusDelisted {
		t.Fatalf("the listing should be delisted: %+v", row)
	}
	if row.Name != asset.Name || row.Visibility != asset.Visibility || row.Build != asset.Build {
		t.Fatalf("delisting must only change the status, got %+v", row)
	}
	if n, _ := CountInstalls(asset.ID); n != 1 {
		t.Fatalf("install records must stay after delisting, got %d", n)
	}

	// A second delist (already delisted) and a stale build are refused.
	if err := DelistListing(asset.ID, asset.Build); !errors.Is(err, ErrListingNotListed) {
		t.Fatalf("second delist: got %v, want ErrListingNotListed", err)
	}
	if err := DelistListing(asset.ID, asset.Build+1); !errors.Is(err, ErrListingNotListed) {
		t.Fatalf("stale-build delist: got %v, want ErrListingNotListed", err)
	}
}

func TestDismissOfferEndsShareAndNotifiesSender(t *testing.T) {
	setupMarketDrill(t)

	asset := sampleListing("Dismiss Skill", "t0")
	asset.Status = StatusListed
	alice, bob := uuid.NewString(), uuid.NewString()
	offer := sampleOffer(asset, "t1", alice, "Alice")
	if err := SaveListingWithOffer(asset, offer, false); err != nil {
		t.Fatalf("failed to save a targeted listing: %v", err)
	}

	// Wrong tenant or another user cannot dismiss it.
	if _, err := DismissOffer(offer.ID, "t2", alice, "Alice"); !errors.Is(err, ErrOfferNotForTenant) {
		t.Fatalf("dismiss from another tenant: got %v, want ErrOfferNotForTenant", err)
	}
	if _, err := DismissOffer(offer.ID, "t1", bob, "Bob"); !errors.Is(err, ErrOfferNotForTenant) {
		t.Fatalf("dismiss by another user: got %v, want ErrOfferNotForTenant", err)
	}
	if row, _ := Get(asset.ID); row == nil || row.Status != StatusListed {
		t.Fatalf("a refused dismiss must not change the asset: %+v", row)
	}

	// Deleting a still-claimable offer ends the share and records who dismissed it.
	state, err := DismissOffer(offer.ID, "t1", alice, "Alice")
	if err != nil || state != OfferStateDismissed {
		t.Fatalf("dismiss available offer: state=%q err=%v", state, err)
	}
	row, _ := Get(asset.ID)
	if row == nil || row.Status != StatusDelisted {
		t.Fatalf("dismissing a claimable offer must delist the asset: %+v", row)
	}
	kept, _ := GetOffer(offer.ID)
	if kept == nil || !kept.DismissedAt.Valid || kept.DismissedByName != "Alice" || !kept.HiddenAt.Valid {
		t.Fatalf("dismissal was not recorded: %+v", kept)
	}
	if list, _ := OffersForTarget("t1", alice); len(list) != 0 {
		t.Fatalf("a deleted message must disappear from the recipient inbox: %+v", list)
	}
	if _, err := ClaimOffer(asset.ID, asset.Build, "t1", alice, "Alice"); !errors.Is(err, ErrOfferUnavailable) {
		t.Fatalf("claim after dismiss: got %v, want ErrOfferUnavailable", err)
	}
	// Idempotent second delete reports the same state.
	if state2, err := DismissOffer(offer.ID, "t1", alice, "Alice"); err != nil || state2 != OfferStateDismissed {
		t.Fatalf("second dismiss: state=%q err=%v", state2, err)
	}
	// The sender keeps the dismissed record.
	if sender, _ := GetOfferForBuild(asset.ID, asset.Build); sender == nil || !sender.DismissedAt.Valid {
		t.Fatalf("the sender record should keep the dismissal: %+v", sender)
	}
}

func TestDismissClaimedAndUnavailableOnlyHide(t *testing.T) {
	setupMarketDrill(t)

	// Claimed offer: deleting the message must not erase the claim.
	asset := sampleListing("Claimed Skill", "t0")
	asset.Status = StatusListed
	offer := sampleOffer(asset, "t1", "", "")
	if err := SaveListingWithOffer(asset, offer, false); err != nil {
		t.Fatalf("failed to save a targeted listing: %v", err)
	}
	if _, err := ClaimOffer(asset.ID, asset.Build, "t1", "", "Alice"); err != nil {
		t.Fatalf("claim failed: %v", err)
	}
	state, err := DismissOffer(offer.ID, "t1", "", "Bob")
	if err != nil || state != OfferStateClaimed {
		t.Fatalf("dismiss claimed offer: state=%q err=%v", state, err)
	}
	kept, _ := GetOffer(offer.ID)
	if kept == nil || !kept.ClaimedAt.Valid || kept.DismissedAt.Valid || !kept.HiddenAt.Valid {
		t.Fatalf("dismissing a claimed offer must only set hidden_at: %+v", kept)
	}
	if list, _ := OffersForTarget("t1", ""); len(list) != 0 {
		t.Fatalf("claimed message should be hidden from the inbox after deletion: %+v", list)
	}

	// Offer cancelled by the sender: recipient deletion only hides it; sender keeps "unavailable", not "dismissed".
	asset2 := sampleListing("Cancelled Skill", "t0")
	asset2.Status = StatusListed
	offer2 := sampleOffer(asset2, "t1", "", "")
	if err := SaveListingWithOffer(asset2, offer2, false); err != nil {
		t.Fatalf("failed to save a targeted listing: %v", err)
	}
	if err := CancelOffer(asset2.ID, asset2.Build); err != nil {
		t.Fatalf("cancel failed: %v", err)
	}
	state, err = DismissOffer(offer2.ID, "t1", "", "Bob")
	if err != nil || state != OfferStateUnavailable {
		t.Fatalf("dismiss cancelled offer: state=%q err=%v", state, err)
	}
	kept2, _ := GetOffer(offer2.ID)
	if kept2 == nil || kept2.DismissedAt.Valid || !kept2.HiddenAt.Valid {
		t.Fatalf("dismissing a cancelled offer must not mark it dismissed: %+v", kept2)
	}

	if _, err := DismissOffer(uuid.NewString(), "t1", "", "Bob"); !errors.Is(err, ErrOfferNotFound) {
		t.Fatalf("missing offer: got %v, want ErrOfferNotFound", err)
	}
}

func TestDismissOfferConcurrentWithClaim(t *testing.T) {
	setupMarketDrill(t)

	for i := 0; i < 5; i++ {
		asset := sampleListing("Dismiss Race "+uuid.NewString(), "t0")
		asset.Status = StatusListed
		offer := sampleOffer(asset, "t1", "", "")
		if err := SaveListingWithOffer(asset, offer, false); err != nil {
			t.Fatalf("failed to save a targeted listing: %v", err)
		}

		var wg sync.WaitGroup
		var claimErr, dismissErr error
		var dismissState string
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, claimErr = ClaimOffer(asset.ID, asset.Build, "t1", "", "Alice")
		}()
		go func() {
			defer wg.Done()
			dismissState, dismissErr = DismissOffer(offer.ID, "t1", "", "Bob")
		}()
		wg.Wait()

		if dismissErr != nil {
			t.Fatalf("dismiss returned error: %v", dismissErr)
		}
		claimWon := claimErr == nil
		dismissWon := dismissState == OfferStateDismissed
		if claimWon == dismissWon {
			t.Fatalf("exactly one of claim/dismiss must win: claimErr=%v dismissState=%q", claimErr, dismissState)
		}
		if !claimWon && !errors.Is(claimErr, ErrOfferUnavailable) && !errors.Is(claimErr, ErrOfferClaimed) {
			t.Fatalf("losing claim error: %v", claimErr)
		}
	}
}

func TestCancelOfferBeforeAndAfterClaim(t *testing.T) {
	setupMarketDrill(t)

	asset := sampleListing("Cancel Skill", "t0")
	asset.Status = StatusListed
	if err := SaveListingWithOffer(asset, sampleOffer(asset, "t1", "", ""), false); err != nil {
		t.Fatalf("failed to save a targeted listing: %v", err)
	}

	// The sender may cancel an unclaimed share; the offer becomes unavailable and the asset is delisted.
	if err := CancelOffer(asset.ID, asset.Build); err != nil {
		t.Fatalf("cancel an unclaimed share failed: %v", err)
	}
	row, _ := Get(asset.ID)
	if row == nil || row.Status != StatusDelisted {
		t.Fatalf("cancel must delist the asset: %+v", row)
	}
	if list, _ := OffersForTarget("t1", ""); len(list) != 1 || list[0].ClaimedAt.Valid {
		t.Fatalf("the recipient should still see the cancelled offer as unclaimed history: %+v", list)
	}
	if _, err := ClaimOffer(asset.ID, asset.Build, "t1", "", "Alice"); !errors.Is(err, ErrOfferUnavailable) {
		t.Fatalf("claim after cancel: got %v, want ErrOfferUnavailable", err)
	}

	// Re-list to t1 with a fresh snapshot, claim it, and verify cancel is refused afterwards.
	relisted := *row
	relisted.Build = 2
	relisted.Status = StatusListed
	if err := SaveListingWithOffer(&relisted, sampleOffer(&relisted, "t1", "", ""), true); err != nil {
		t.Fatalf("failed to re-list: %v", err)
	}
	if _, err := ClaimOffer(relisted.ID, relisted.Build, "t1", "", "Alice"); err != nil {
		t.Fatalf("claim failed: %v", err)
	}
	if err := CancelOffer(relisted.ID, relisted.Build); !errors.Is(err, ErrOfferClaimed) {
		t.Fatalf("cancel after claim: got %v, want ErrOfferClaimed", err)
	}

	// A non-targeted snapshot cannot be cancelled through this path.
	market := relisted
	market.Build = 3
	market.Visibility = VisibilityAll
	if err := UpdateListing(&market); err != nil {
		t.Fatalf("failed to re-list as market: %v", err)
	}
	if err := CancelOffer(market.ID, market.Build); !errors.Is(err, ErrOfferNotTargeted) {
		t.Fatalf("cancel on a market snapshot: got %v, want ErrOfferNotTargeted", err)
	}
}

func TestTargetedOfferConcurrentClaimOnlyOneWins(t *testing.T) {
	setupMarketDrill(t)

	asset := sampleListing("Race Skill", "t0")
	asset.Status = StatusListed
	if err := SaveListingWithOffer(asset, sampleOffer(asset, "t1", "", ""), false); err != nil {
		t.Fatalf("failed to save a targeted listing: %v", err)
	}

	const n = 4
	var wg sync.WaitGroup
	wins, claimedErrs := 0, 0
	var mu sync.Mutex
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			offer, err := ClaimOffer(asset.ID, asset.Build, "t1", "", "user")
			mu.Lock()
			defer mu.Unlock()
			if err == nil && offer != nil {
				wins++
			} else if errors.Is(err, ErrOfferClaimed) || errors.Is(err, ErrOfferUnavailable) {
				claimedErrs++
			}
		}(i)
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("exactly one concurrent claim must win, got %d wins / %d refused", wins, claimedErrs)
	}
}

func TestTargetedOfferUserScopeAndRead(t *testing.T) {
	setupMarketDrill(t)

	asset := sampleListing("Scoped Skill", "t0")
	asset.Status = StatusListed
	alice, bob := uuid.NewString(), uuid.NewString()
	offer := sampleOffer(asset, "t1", alice, "Alice")
	if err := SaveListingWithOffer(asset, offer, false); err != nil {
		t.Fatalf("failed to save a targeted listing: %v", err)
	}

	// A user-addressed offer is visible to Alice, not to Bob.
	if list, _ := OffersForTarget("t1", alice); len(list) != 1 {
		t.Fatalf("the addressed user should see the offer: %+v", list)
	}
	if list, _ := OffersForTarget("t1", bob); len(list) != 0 {
		t.Fatalf("another user must not see a user-addressed offer: %+v", list)
	}

	// Only the addressed user may mark it read.
	if ok, _ := MarkOfferRead(offer.ID, "t1", bob); ok {
		t.Fatalf("Bob must not be able to mark Alice's offer read")
	}
	if ok, _ := MarkOfferRead(offer.ID, "t1", alice); !ok {
		t.Fatalf("Alice should be able to mark her offer read")
	}
	if ok, _ := MarkOfferRead(offer.ID, "t2", alice); ok {
		t.Fatalf("another tenant must not be able to mark the offer read")
	}
	read, _ := GetOffer(offer.ID)
	if read == nil || !read.ReadAt.Valid {
		t.Fatalf("read_at was not recorded: %+v", read)
	}

	// A tenant-wide offer is visible to every user of the tenant.
	asset2 := sampleListing("Tenant Wide", "t0")
	asset2.Status = StatusListed
	if err := SaveListingWithOffer(asset2, sampleOffer(asset2, "t1", "", ""), false); err != nil {
		t.Fatalf("failed to save a tenant-wide offer: %v", err)
	}
	if list, _ := OffersForTarget("t1", alice); len(list) != 2 {
		t.Fatalf("Alice should see both the user-addressed and the tenant-wide offer: %+v", list)
	}
	if list, _ := OffersForTarget("t1", bob); len(list) != 1 || list[0].AssetID != asset2.ID {
		t.Fatalf("Bob should see only the tenant-wide offer: %+v", list)
	}
}

func TestTargetedOfferRelistAndMarketReset(t *testing.T) {
	setupMarketDrill(t)

	asset := sampleListing("Relist Skill", "t0")
	asset.Status = StatusListed
	if err := SaveListingWithOffer(asset, sampleOffer(asset, "t1", "", ""), false); err != nil {
		t.Fatalf("failed to save a targeted listing: %v", err)
	}

	// Re-list as a targeted share to t2: the old offer no longer applies to the new snapshot.
	relisted := *asset
	relisted.Build = 2
	if err := SaveListingWithOffer(&relisted, sampleOffer(&relisted, "t2", "", ""), true); err != nil {
		t.Fatalf("failed to re-list as a targeted share: %v", err)
	}
	if seen, _ := List(Filter{VisibleTo: "t1", Status: StatusListed}); len(seen) != 0 {
		t.Fatalf("t1 must lose visibility after re-targeting t2, got %d", len(seen))
	}
	if seen, _ := List(Filter{VisibleTo: "t2", Status: StatusListed}); len(seen) != 1 {
		t.Fatalf("t2 should see the re-targeted asset, got %d", len(seen))
	}
	if has, _ := HasOfferForBuild(asset.ID, 1); !has {
		t.Fatalf("the old snapshot offer should still exist in history")
	}

	// Re-list as an ordinary market listing: allowlist is cleared back to visibility=all.
	market := relisted
	market.Build = 3
	market.Visibility = VisibilityAll
	if err := UpdateListing(&market); err != nil {
		t.Fatalf("failed to re-list as a market asset: %v", err)
	}
	if err := ClearOfferVisibility(asset.ID); err != nil {
		t.Fatalf("clear offer visibility failed: %v", err)
	}
	row, _ := Get(asset.ID)
	if row == nil || row.Visibility != VisibilityAll {
		t.Fatalf("a market re-list must clear the target-only allowlist: %+v", row)
	}
	if schemas, _ := VisibleSchemas(asset.ID); len(schemas) != 0 {
		t.Fatalf("allowlist rows should be cleared: %v", schemas)
	}
	if has, _ := HasOfferForBuild(asset.ID, market.Build); has {
		t.Fatalf("the market snapshot must not carry an offer")
	}
}
