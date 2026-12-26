package share

import (
	"errors"
	"strings"

	"flame/nexus/shared/db"
	"flame/nexus/shared/repository/sharedassets"
	"flame/nexus/shared/tenants"
	"flame/tools/xhttp"

	"github.com/gin-gonic/gin"
)

// ListOffers lists the one-shot targeted shares addressed to this tenant: tenant-wide offers plus
// the ones addressed to the signed-in user personally (never another user's).
//
// Claimed offers stay in the list as history; offers whose snapshot was superseded before being
// claimed are filtered out by the repository.
func ListOffers(c *gin.Context) {
	info, ok := mustAuth(c)
	if !ok {
		return
	}
	offers, err := sharedassets.OffersForTarget(info.Schema, info.ID)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, assetErrMsg("query offers", err), "")
		return
	}
	installed := sharedassets.InstalledBuilds(info.Schema)
	items := make([]gin.H, 0, len(offers))
	unread := 0
	for i := range offers {
		o := &offers[i]
		asset, aerr := sharedassets.Get(o.AssetID)
		if aerr != nil {
			xhttp.ErrCode(c, "common.internal", nil, assetErrMsg("query asset", aerr), "")
			return
		}
		state := sharedassets.OfferStateAvailable
		if o.ClaimedAt.Valid {
			state = sharedassets.OfferStateClaimed
		} else if asset == nil || asset.Build != o.Build || asset.Status != sharedassets.StatusListed {
			state = sharedassets.OfferStateUnavailable
		}
		if !o.ReadAt.Valid && state == sharedassets.OfferStateAvailable {
			unread++
		}
		item := gin.H{
			"id":              o.ID,
			"asset_id":        o.AssetID,
			"build":           o.Build,
			"note":            o.Note,
			"source_schema":   o.SourceSchema,
			"source_tenant":   sharedassets.TenantDisplayName(o.SourceSchema),
			"target_users":    o.TargetUsers,
			"created_at":      o.CreatedAt,
			"claimed_by_name": o.ClaimedByName,
			"state":           state,
		}
		if o.ReadAt.Valid {
			item["read_at"] = o.ReadAt.Time
		}
		if o.ClaimedAt.Valid {
			item["claimed_at"] = o.ClaimedAt.Time
		}
		if asset != nil {
			_, has := installed[asset.ID]
			item["asset"] = assetView(asset, has)
			item["source_by_name"] = asset.ListedByName
		}
		items = append(items, item)
	}
	xhttp.OkJSON(c, "Success", gin.H{
		"items":  items,
		"total":  len(items),
		"unread": unread,
	}, "")
}

// offerSummary is the compact offer view attached to a listing in "my assets" (target tenant, note,
// and whether it has been claimed, deleted by the recipient, or cancelled / delisted).
func offerSummary(o *sharedassets.Offer, assetStatus string) gin.H {
	state := sharedassets.OfferStateAvailable
	switch {
	case o.ClaimedAt.Valid:
		state = sharedassets.OfferStateClaimed
	case o.DismissedAt.Valid:
		state = sharedassets.OfferStateDismissed
	case assetStatus != sharedassets.StatusListed:
		state = sharedassets.OfferStateUnavailable
	}
	v := gin.H{
		"id":            o.ID,
		"build":         o.Build,
		"target_schema": o.TargetSchema,
		"target_tenant": sharedassets.TenantDisplayName(o.TargetSchema),
		"target_users":  o.TargetUsers,
		"note":          o.Note,
		"created_at":    o.CreatedAt,
		"state":         state,
	}
	if o.ReadAt.Valid {
		v["read_at"] = o.ReadAt.Time
	}
	if o.ClaimedAt.Valid {
		v["claimed_at"] = o.ClaimedAt.Time
	}
	if o.ClaimedByName != "" {
		v["claimed_by_name"] = o.ClaimedByName
	}
	if o.DismissedAt.Valid {
		v["dismissed_at"] = o.DismissedAt.Time
	}
	if o.DismissedByName != "" {
		v["dismissed_by_name"] = o.DismissedByName
	}
	return v
}

// DeleteOffer removes one received share message (DELETE /admin/share/offers/:id).
//
// Deleting a still-claimable offer ends the share (asset delisted, sender sees "deleted by the
// recipient"); deleting a claimed or unavailable one only hides the message on this side.
func DeleteOffer(c *gin.Context) {
	info, ok := mustAuth(c)
	if !ok {
		return
	}
	id := c.Param("id")
	state, err := sharedassets.DismissOffer(id, info.Schema, info.ID, info.Name)
	if err != nil {
		switch {
		case errors.Is(err, sharedassets.ErrOfferNotFound), errors.Is(err, sharedassets.ErrOfferNotForTenant):
			xhttp.ErrCode(c, "asset.offer_not_found", map[string]any{"id": id},
				"this share offer does not exist or is not addressed to you", "")
		default:
			xhttp.ErrCode(c, "common.internal", nil, assetErrMsg("delete offer", err), "")
		}
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"id": id, "state": state}, "")
}

// ListTargetTenants lists the active tenants (other than the caller's own) that a targeted share
// can be addressed to. It only feeds the picker dropdown; the listing endpoint re-validates the
// target schema and user.
func ListTargetTenants(c *gin.Context) {
	info, ok := mustAuth(c)
	if !ok {
		return
	}
	tenants, err := sharedassets.ActiveTenants(info.Schema)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, assetErrMsg("list target tenants", err), "")
		return
	}
	items := make([]gin.H, 0, len(tenants))
	for _, t := range tenants {
		items = append(items, gin.H{"schema": t.Schema, "display_name": t.DisplayName})
	}
	xhttp.OkJSON(c, "Success", gin.H{"items": items, "total": len(items)}, "")
}

// ListTargetUsers lists the active management users of one target tenant (GET
// /admin/share/target-tenants/:schema/users) for the notify-users multi-select. It only feeds the
// picker; the listing endpoint re-validates every chosen id.
func ListTargetUsers(c *gin.Context) {
	info, ok := mustAuth(c)
	if !ok {
		return
	}
	schema := strings.TrimSpace(c.Param("schema"))
	if schema == "" || len(schema) > 32 || schema == info.Schema {
		xhttp.ErrCode(c, "asset.offer_invalid_target", map[string]any{"target": schema},
			"the target tenant is invalid or is your own tenant", "")
		return
	}
	active, terr := tenants.IsActive(schema)
	if terr != nil {
		xhttp.ErrCode(c, "common.internal", nil, "check target tenant: "+terr.Error(), "")
		return
	}
	if !active {
		xhttp.ErrCode(c, "asset.offer_invalid_target", map[string]any{"target": schema},
			"target tenant not found or not active", "")
		return
	}
	rows, err := db.DB.Query(`SELECT id, name, COALESCE(display_name, '') FROM ` + tenantTable(schema, "users") +
		` WHERE role = 'manage' AND status = 'active' ORDER BY name`)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "list target users: "+err.Error(), "")
		return
	}
	defer rows.Close()
	items := make([]gin.H, 0, 8)
	for rows.Next() {
		var id, name, displayName string
		if err := rows.Scan(&id, &name, &displayName); err != nil {
			xhttp.ErrCode(c, "common.internal", nil, "scan target user: "+err.Error(), "")
			return
		}
		items = append(items, gin.H{"id": id, "name": name, "display_name": displayName})
	}
	if err := rows.Err(); err != nil {
		xhttp.ErrCode(c, "common.internal", nil, "list target users: "+err.Error(), "")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"items": items, "total": len(items)}, "")
}

// MarkOfferRead marks one offer read by its recipient (idempotent).
func MarkOfferRead(c *gin.Context) {
	info, ok := mustAuth(c)
	if !ok {
		return
	}
	id := c.Param("id")
	found, err := sharedassets.MarkOfferRead(id, info.Schema, info.ID)
	if err != nil {
		xhttp.ErrCode(c, "common.internal", nil, assetErrMsg("mark offer read", err), "")
		return
	}
	if !found {
		xhttp.ErrCode(c, "asset.offer_not_found", map[string]any{"id": id},
			"this share offer does not exist or is not addressed to you", "")
		return
	}
	xhttp.OkJSON(c, "Success", gin.H{"read": true}, "")
}
