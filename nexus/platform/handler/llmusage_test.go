package handler

import (
	"testing"

	tenantsrepo "flame/nexus/platform/repository/tenants"
	"flame/nexus/shared/repository/llmusage"
)

func TestMergePlatformUsageItemsIncludesZeroUsageTenants(t *testing.T) {
	tenants := []tenantsrepo.Tenant{
		{Schema: "t0", DisplayName: "Tenant Zero", Status: "active"},
		{Schema: "t1", DisplayName: "", Status: "suspended"},
		{Schema: "t2", DisplayName: "Deleted", Status: "deleted"},
		{Schema: "t3", DisplayName: "Three", Status: "active"},
	}
	usage := []llmusage.TenantUsageRow{
		{Schema: "t1", Calls: 2, ErrorCalls: 1, TotalTokens: 100},
		{Schema: "t0", Calls: 1, TotalTokens: 15},
		{Schema: "t2", Calls: 9, TotalTokens: 999}, // deleted tenant: should not appear
		{Schema: "tx", Calls: 5, TotalTokens: 50},  // unknown tenant: not manageable, skipped
	}
	grants := map[string]bool{"t0": false}

	items := mergePlatformUsageItems(tenants, usage, grants)
	if len(items) != 3 {
		t.Fatalf("got %d items, want 3: %+v", len(items), items)
	}
	// Usage order preserved (t1 then t0), zero-usage tenant (t3) appended after.
	if items[0]["schema"] != "t1" || items[0]["has_usage"] != true || items[0]["calls"] != int64(2) {
		t.Fatalf("items[0] = %+v", items[0])
	}
	if items[0]["display_name"] != "t1" {
		t.Fatalf("empty display name should fall back to schema: %+v", items[0])
	}
	if items[0]["purge_allowed"] != true {
		t.Fatalf("default purge_allowed should be true: %+v", items[0])
	}
	if items[1]["schema"] != "t0" || items[1]["purge_allowed"] != false {
		t.Fatalf("revoked grant not reflected: %+v", items[1])
	}
	zero := items[2]
	if zero["schema"] != "t3" || zero["has_usage"] != false || zero["calls"] != 0 || zero["total_tokens"] != 0 || zero["cost"] != nil {
		t.Fatalf("zero-usage tenant row wrong: %+v", zero)
	}
	if zero["purge_allowed"] != true || zero["display_name"] != "Three" {
		t.Fatalf("zero-usage tenant metadata wrong: %+v", zero)
	}
}

func TestMergePlatformUsageItemsLedgerOnlyFallback(t *testing.T) {
	usage := []llmusage.TenantUsageRow{{Schema: "t2", Calls: 9, TotalTokens: 999}}
	items := mergePlatformUsageItems(nil, usage, nil)
	if len(items) != 1 || items[0]["schema"] != "t2" || items[0]["has_usage"] != true || items[0]["purge_allowed"] != true {
		t.Fatalf("ledger-only fallback = %+v", items)
	}
}
