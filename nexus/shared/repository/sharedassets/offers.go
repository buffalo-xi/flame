package sharedassets

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"flame/nexus/shared/db"
)

// Offer states exposed to the UI (derived, not stored).
const (
	OfferStateAvailable   = "available"
	OfferStateClaimed     = "claimed"
	OfferStateDismissed   = "dismissed"
	OfferStateUnavailable = "unavailable"
)

// Errors returned by ClaimOffer / CancelOffer / DismissOffer.
var (
	// ErrOfferClaimed means the one-shot offer exists for this asset snapshot but was already claimed.
	ErrOfferClaimed = errors.New("this one-time share has already been claimed")
	// ErrOfferNotForTenant means the offer targets a different tenant / user.
	ErrOfferNotForTenant = errors.New("this share is not addressed to this tenant")
	// ErrOfferUnavailable means the asset is no longer listed (delisted, deleted or otherwise changed) while claiming.
	ErrOfferUnavailable = errors.New("this share is no longer available")
	// ErrOfferNotTargeted means the asset snapshot has no targeted-share offer at all.
	ErrOfferNotTargeted = errors.New("this listing is not a targeted share")
	// ErrOfferNotFound means the offer id does not exist.
	ErrOfferNotFound = errors.New("share offer not found")
	// ErrListingNotListed means a plain listing delist matched no row (stale build or not listed).
	ErrListingNotListed = errors.New("this listing is no longer listed")
)

// OfferTargetUser is one notified management user of the target tenant (id = {schema}.users.id,
// name = display-name snapshot). An empty TargetUsers list means the offer is addressed to the
// whole target tenant (every management user sees it in "Received shares").
type OfferTargetUser struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// offerColumns matches the Scan order of scanOffer (change both together).
const offerColumns = `id, asset_id, build, source_schema, target_schema, target_users,
	note, created_at, read_at, claimed_at, claimed_by, claimed_by_name,
	dismissed_at, dismissed_by, dismissed_by_name, hidden_at`

// Offer is one one-shot targeted share (platform.shared_asset_offers).
type Offer struct {
	ID              string
	AssetID         string
	Build           int
	SourceSchema    string
	TargetSchema    string
	TargetUsers     []OfferTargetUser
	Note            string
	CreatedAt       time.Time
	ReadAt          sql.NullTime
	ClaimedAt       sql.NullTime
	ClaimedBy       sql.NullString
	ClaimedByName   string
	DismissedAt     sql.NullTime
	DismissedBy     sql.NullString
	DismissedByName string
	HiddenAt        sql.NullTime
}

func scanOffer(sc interface{ Scan(...any) error }, o *Offer) error {
	var rawUsers []byte
	if err := sc.Scan(
		&o.ID, &o.AssetID, &o.Build, &o.SourceSchema, &o.TargetSchema,
		&rawUsers, &o.Note, &o.CreatedAt,
		&o.ReadAt, &o.ClaimedAt, &o.ClaimedBy, &o.ClaimedByName,
		&o.DismissedAt, &o.DismissedBy, &o.DismissedByName, &o.HiddenAt,
	); err != nil {
		return err
	}
	o.TargetUsers = []OfferTargetUser{}
	if len(rawUsers) > 0 {
		if err := json.Unmarshal(rawUsers, &o.TargetUsers); err != nil {
			return err
		}
		if o.TargetUsers == nil {
			o.TargetUsers = []OfferTargetUser{}
		}
	}
	return nil
}

// offerTargetsUser reports whether the offer is visible to userID in "Received shares": an empty
// target list is tenant-wide, otherwise the user must be one of the notified users.
func offerTargetsUser(o *Offer, userID string) bool {
	if len(o.TargetUsers) == 0 {
		return true
	}
	for _, u := range o.TargetUsers {
		if u.ID == userID {
			return true
		}
	}
	return false
}

// SaveListingWithOffer writes a targeted listing in one transaction: the asset row (insert or
// re-list overwrite), the allow-list row for the target tenant, and the offer itself.
//
// Visibility is forced to allowlist inside the same transaction so a review-exempt (immediately
// listed) asset is never visible to every tenant even for a moment before the allow-list lands.
func SaveListingWithOffer(a *Asset, offer *Offer, update bool) error {
	tx, err := db.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if update {
		res, uerr := tx.Exec(`UPDATE `+table("shared_assets")+`
			SET display_name = $2, description = $3, source_id = $4::uuid, build = $5,
			    status = $6, visibility = $7, manifest = $8::jsonb, payload = $9::jsonb,
			    listed_by = $10::uuid, listed_by_name = $11,
			    reviewed_by = NULL, reviewed_at = NULL, review_note = '', updated_at = now()
			WHERE id = $1 AND build < $5`,
			a.ID, a.DisplayName, a.Description, a.SourceID, a.Build,
			a.Status, VisibilityAllowlist, string(a.Manifest), string(a.Payload),
			a.ListedBy, a.ListedByName)
		if uerr = staleOrErr(res, uerr); uerr != nil {
			return uerr
		}
	} else {
		if _, ierr := tx.Exec(`INSERT INTO `+table("shared_assets")+`
			(id, kind, name, display_name, description, source_schema, source_id, build,
			 status, visibility, manifest, payload, listed_by, listed_by_name,
			 origin_server, origin_asset_id, imported_at, imported_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7::uuid,$8,$9,$10,$11::jsonb,$12::jsonb,$13::uuid,$14,
			        $15,$16::uuid,$17,$18::uuid)`,
			a.ID, a.Kind, a.Name, a.DisplayName, a.Description, a.SourceSchema, a.SourceID,
			a.Build, a.Status, VisibilityAllowlist, string(a.Manifest), string(a.Payload),
			a.ListedBy, a.ListedByName,
			a.OriginServer, a.OriginAssetID, a.ImportedAt, a.ImportedBy); ierr != nil {
			return ierr
		}
	}

	// The allow-list is exactly the target tenant (replace any previous rows wholesale).
	if _, err := tx.Exec(`DELETE FROM `+table("shared_asset_tenants")+` WHERE asset_id = $1`, a.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO `+table("shared_asset_tenants")+` (asset_id, schema_name)
		VALUES ($1,$2) ON CONFLICT DO NOTHING`, a.ID, offer.TargetSchema); err != nil {
		return err
	}

	offer.AssetID = a.ID
	offer.Build = a.Build
	offer.SourceSchema = a.SourceSchema
	if offer.TargetUsers == nil {
		offer.TargetUsers = []OfferTargetUser{}
	}
	targetUsersJSON, err := json.Marshal(offer.TargetUsers)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO `+table("shared_asset_offers")+`
		(id, asset_id, build, source_schema, target_schema, target_users, note)
		VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6::jsonb, $7)`,
		offer.ID, offer.AssetID, offer.Build, offer.SourceSchema, offer.TargetSchema,
		string(targetUsersJSON), offer.Note); err != nil {
		return err
	}
	return tx.Commit()
}

// ClearOfferVisibility resets the listing back to "visible to every tenant" once a tenant re-lists
// it as a normal market asset. It is a no-op when the asset was never targeted by an offer, so the
// platform-managed allow-list of an ordinary listing keeps its existing behaviour.
func ClearOfferVisibility(assetID string) error {
	tx, err := db.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var offers int
	if err := tx.QueryRow(`SELECT count(*) FROM `+table("shared_asset_offers")+` WHERE asset_id = $1`, assetID).Scan(&offers); err != nil {
		return err
	}
	if offers == 0 {
		return tx.Commit()
	}
	if _, err := tx.Exec(`UPDATE `+table("shared_assets")+`
		SET visibility = $2, updated_at = now() WHERE id = $1`, assetID, VisibilityAll); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM `+table("shared_asset_tenants")+` WHERE asset_id = $1`, assetID); err != nil {
		return err
	}
	return tx.Commit()
}

// GetOffer fetches one offer by id; missing returns (nil, nil).
func GetOffer(id string) (*Offer, error) {
	var o Offer
	if err := scanOffer(db.DB.QueryRow(`SELECT `+offerColumns+` FROM `+table("shared_asset_offers")+` WHERE id = $1`, id), &o); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &o, nil
}

// GetOfferForBuild returns the offer attached to one asset snapshot, or nil when the snapshot was
// listed as an ordinary market asset.
func GetOfferForBuild(assetID string, build int) (*Offer, error) {
	var o Offer
	err := scanOffer(db.DB.QueryRow(`SELECT `+offerColumns+` FROM `+table("shared_asset_offers")+`
		WHERE asset_id = $1 AND build = $2 ORDER BY created_at DESC LIMIT 1`, assetID, build), &o)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// HasOfferForBuild reports whether current snapshot of the asset is a targeted share (the platform
// visibility editor uses it to refuse changing visibility that belongs to an offer).
func HasOfferForBuild(assetID string, build int) (bool, error) {
	var one int
	err := db.DB.QueryRow(`SELECT 1 FROM `+table("shared_asset_offers")+`
		WHERE asset_id = $1 AND build = $2 LIMIT 1`, assetID, build).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// ClaimOffer claims the one-shot offer of this snapshot for the installing tenant.
//
// Return contract:
//   - (nil, nil): this snapshot has no offer at all - a normal market listing, install proceeds;
//   - (offer, nil): claimed now; status was flipped to delisted in the same transaction;
//   - (nil, ErrOfferClaimed / ErrOfferNotForTenant / ErrOfferUnavailable): install must be refused.
//
// The offer row is locked FOR UPDATE so two concurrent installs in the same tenant cannot both win.
func ClaimOffer(assetID string, build int, schema, userID, userName string) (*Offer, error) {
	tx, err := db.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var o Offer
	err = scanOffer(tx.QueryRow(`SELECT `+offerColumns+` FROM `+table("shared_asset_offers")+`
		WHERE asset_id = $1 AND build = $2 ORDER BY created_at DESC LIMIT 1 FOR UPDATE`, assetID, build), &o)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if o.ClaimedAt.Valid {
		return nil, ErrOfferClaimed
	}
	if o.DismissedAt.Valid {
		return nil, ErrOfferUnavailable
	}
	if o.TargetSchema != schema {
		return nil, ErrOfferNotForTenant
	}
	if _, err := tx.Exec(`UPDATE `+table("shared_asset_offers")+`
		SET claimed_at = now(), claimed_by = NULLIF($2, '')::uuid, claimed_by_name = $3
		WHERE id = $1`, o.ID, userID, userName); err != nil {
		return nil, err
	}
	res, err := tx.Exec(`UPDATE `+table("shared_assets")+`
		SET status = $2, updated_at = now() WHERE id = $1 AND status = $3`,
		assetID, StatusDelisted, StatusListed)
	if err != nil {
		return nil, err
	}
	if n, nerr := res.RowsAffected(); nerr != nil || n == 0 {
		return nil, ErrOfferUnavailable
	}
	var claimedAt time.Time
	if err := tx.QueryRow(`SELECT now()`).Scan(&claimedAt); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	o.ClaimedAt = sql.NullTime{Time: claimedAt, Valid: true}
	o.ClaimedBy = sql.NullString{String: userID, Valid: userID != ""}
	o.ClaimedByName = userName
	return &o, nil
}

// RestoreOffer rolls a claim back after a failed install: the offer becomes claimable again and the
// listing returns to listed (same snapshot).
//
// It only touches rows that are still in the claimed state (the offer's claimed_at is non-null and
// the asset is delisted), so a manual delist by the platform that happened in between is not undone.
func RestoreOffer(offerID, assetID string, build int) error {
	tx, err := db.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.Exec(`UPDATE `+table("shared_asset_offers")+`
		SET claimed_at = NULL, claimed_by = NULL, claimed_by_name = ''
		WHERE id = $1 AND claimed_at IS NOT NULL`, offerID)
	if err != nil {
		return err
	}
	if n, nerr := res.RowsAffected(); nerr != nil {
		return nerr
	} else if n == 0 {
		return tx.Commit() // already restored / nothing to undo
	}
	if _, err := tx.Exec(`UPDATE `+table("shared_assets")+`
		SET status = $2, updated_at = now() WHERE id = $1 AND build = $3 AND status = $4`,
		assetID, StatusListed, build, StatusDelisted); err != nil {
		return err
	}
	return tx.Commit()
}

// CancelOffer lets the sender withdraw an unclaimed one-shot share: the offer row is locked (the
// same lock ClaimOffer takes, so a concurrent install and a cancel cannot both win) and the asset
// is flipped to delisted. A claimed offer cannot be cancelled (the copy is already installed).
func CancelOffer(assetID string, build int) error {
	tx, err := db.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var offerID string
	var claimedAt sql.NullTime
	err = tx.QueryRow(`SELECT id, claimed_at FROM `+table("shared_asset_offers")+`
		WHERE asset_id = $1 AND build = $2 ORDER BY created_at DESC LIMIT 1 FOR UPDATE`, assetID, build).
		Scan(&offerID, &claimedAt)
	if err == sql.ErrNoRows {
		return ErrOfferNotTargeted
	}
	if err != nil {
		return err
	}
	if claimedAt.Valid {
		return ErrOfferClaimed
	}
	res, err := tx.Exec(`UPDATE `+table("shared_assets")+`
		SET status = $2, updated_at = now() WHERE id = $1 AND build = $3 AND status = $4`,
		assetID, StatusDelisted, build, StatusListed)
	if err != nil {
		return err
	}
	if n, nerr := res.RowsAffected(); nerr != nil || n == 0 {
		return ErrOfferUnavailable
	}
	return tx.Commit()
}

// DelistListing takes an ordinary (non-offer) listing off the market: one conditional update on
// the current snapshot, so a stale build or an already-delisted row reports ErrListingNotListed
// instead of silently flipping a newer snapshot. Installed copies and install records stay.
func DelistListing(assetID string, build int) error {
	res, err := db.DB.Exec(`UPDATE `+table("shared_assets")+`
		SET status = $2, updated_at = now() WHERE id = $1 AND build = $3 AND status = $4`,
		assetID, StatusDelisted, build, StatusListed)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrListingNotListed
	}
	return nil
}

// DismissOffer deletes one received share message. It returns the resulting offer state.
//
//   - claimed offer         -> only hidden_at is set (the message disappears; claim and install record stay);
//   - available unclaimed   -> dismissed_at/by/name + hidden_at are set and the asset is delisted:
//     the recipient declined the share, and the sender sees "deleted by the recipient";
//   - unavailable (cancelled by sender / superseded snapshot) -> only hidden_at is set, sender state unchanged.
//
// The offer row is locked FOR UPDATE - the same lock ClaimOffer and CancelOffer take - so a
// concurrent install and a delete cannot both win. The state returned is one of the OfferState* constants.
func DismissOffer(offerID, schema, userID, userName string) (string, error) {
	tx, err := db.DB.Begin()
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	var o Offer
	err = scanOffer(tx.QueryRow(`SELECT `+offerColumns+` FROM `+table("shared_asset_offers")+`
		WHERE id = $1 FOR UPDATE`, strings.TrimSpace(offerID)), &o)
	if err == sql.ErrNoRows {
		return "", ErrOfferNotFound
	}
	if err != nil {
		return "", err
	}
	if o.TargetSchema != schema || !offerTargetsUser(&o, userID) {
		return "", ErrOfferNotForTenant
	}
	if o.HiddenAt.Valid {
		// Idempotent: report the state that was reached when it was first deleted.
		switch {
		case o.ClaimedAt.Valid:
			return OfferStateClaimed, tx.Commit()
		case o.DismissedAt.Valid:
			return OfferStateDismissed, tx.Commit()
		default:
			return OfferStateUnavailable, tx.Commit()
		}
	}

	if o.ClaimedAt.Valid {
		if _, err := tx.Exec(`UPDATE `+table("shared_asset_offers")+` SET hidden_at = now() WHERE id = $1`, o.ID); err != nil {
			return "", err
		}
		if err := tx.Commit(); err != nil {
			return "", err
		}
		return OfferStateClaimed, nil
	}

	// Still-claimable only when the asset row is on the same snapshot and listed. The offer row is
	// locked, so ClaimOffer / CancelOffer cannot race this transaction; a platform delist could,
	// which the conditional UPDATE below handles (0 rows -> treat as unavailable).
	var assetBuild int
	var assetStatus string
	aerr := tx.QueryRow(`SELECT build, status FROM `+table("shared_assets")+` WHERE id = $1`, o.AssetID).
		Scan(&assetBuild, &assetStatus)
	switch {
	case aerr == sql.ErrNoRows:
		assetStatus = StatusDelisted
	case aerr != nil:
		return "", aerr
	}
	if aerr == nil && assetBuild == o.Build && assetStatus == StatusListed {
		res, uerr := tx.Exec(`UPDATE `+table("shared_assets")+`
			SET status = $2, updated_at = now() WHERE id = $1 AND build = $3 AND status = $4`,
			o.AssetID, StatusDelisted, o.Build, StatusListed)
		if uerr != nil {
			return "", uerr
		}
		if n, nerr := res.RowsAffected(); nerr != nil {
			return "", nerr
		} else if n > 0 {
			if _, err := tx.Exec(`UPDATE `+table("shared_asset_offers")+`
				SET dismissed_at = now(), dismissed_by = NULLIF($2, '')::uuid, dismissed_by_name = $3, hidden_at = now()
				WHERE id = $1`, o.ID, userID, userName); err != nil {
				return "", err
			}
			if err := tx.Commit(); err != nil {
				return "", err
			}
			return OfferStateDismissed, nil
		}
	}

	if _, err := tx.Exec(`UPDATE `+table("shared_asset_offers")+` SET hidden_at = now() WHERE id = $1`, o.ID); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return OfferStateUnavailable, nil
}

// OffersByAsset lists every offer of an asset (newest first) - platform review detail and audit.
func OffersByAsset(assetID string) ([]Offer, error) {
	rows, err := db.DB.Query(`SELECT `+offerColumns+` FROM `+table("shared_asset_offers")+`
		WHERE asset_id = $1 ORDER BY created_at DESC`, assetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Offer, 0, 2)
	for rows.Next() {
		var o Offer
		if err := scanOffer(rows, &o); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// OffersForTarget lists the offers addressed to a tenant (and optionally to one user): a user sees
// tenant-wide offers plus the ones addressed to them personally, never another user's.
//
// Messages deleted by the recipient (hidden_at) are excluded. Offers of a superseded snapshot (the
// lister re-listed, build moved on) are hidden unless they were already claimed - those stay as history.
func OffersForTarget(schema, userID string) ([]Offer, error) {
	rows, err := db.DB.Query(`SELECT `+offerColumns+` FROM `+table("shared_asset_offers")+` o
		WHERE o.target_schema = $1
		  AND o.hidden_at IS NULL
		  AND (jsonb_array_length(o.target_users) = 0 OR EXISTS (
		        SELECT 1 FROM jsonb_array_elements(o.target_users) tu WHERE tu->>'id' = $2))
		  AND (o.claimed_at IS NOT NULL OR o.build = (
		        SELECT a.build FROM `+table("shared_assets")+` a WHERE a.id = o.asset_id))
		ORDER BY o.created_at DESC`, schema, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Offer, 0, 8)
	for rows.Next() {
		var o Offer
		if err := scanOffer(rows, &o); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// MarkOfferRead marks an offer read by its recipient (idempotent). It reports whether the offer
// exists for this tenant/user; another tenant's or another user's offer is reported as not found.
func MarkOfferRead(offerID, schema, userID string) (bool, error) {
	res, err := db.DB.Exec(`UPDATE `+table("shared_asset_offers")+`
		SET read_at = COALESCE(read_at, now())
		WHERE id = $1 AND target_schema = $2
		  AND (jsonb_array_length(target_users) = 0 OR EXISTS (
		        SELECT 1 FROM jsonb_array_elements(target_users) tu WHERE tu->>'id' = $3))`,
		strings.TrimSpace(offerID), schema, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}
