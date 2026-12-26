# Asset marketplace

Five tabs: local market, remote market, received shares, my assets, install history.

## What installing an asset does

"Install" starts with a **pre-check** that shows you three things before you commit:

- whether an entity with that name already exists (overwrite, or rename per the suggestion)
- the dependency list, grouped by type: what is missing, what ships with the package
- the content fingerprint and any notes

Then you pick the install name, optionally the state a custom tool should have after install, and you can
tick "release a version immediately". A name collision asks for overwrite confirmation; a conflicting name
is filled back into the input with a suggestion, so you can retry in place.

The result is a **result page** that does not close itself: what was installed, what was overwritten,
which version was released, which files were skipped. Close it when you are done.

## Listing your own assets

Top right, "List asset": pick a type (skill / custom tool / agent / flow), then the object.

- A private skill cannot be listed on its own.
- Tenants exempt from review list immediately; others go to "pending review" and only appear in other
  tenants' local market once the platform approves them.
- Listing and delisting are marketplace actions: **delisting does not affect copies already installed**.

### Targeted (one-shot) shares

In the listing dialog, choose "Send to one tenant (one-shot)" instead of listing to the market:

- pick the target tenant from the active-tenant list or type its schema by hand (and optionally
  select one or more management users of that tenant to be notified, plus a note);
- only the target tenant can see the asset — other tenants cannot — and platform review still applies;
- every management user of the target tenant can see it in **Received shares** (and in the local market); naming a
  user only decides who gets the reminder;
- the **first successful install** claims the share: the asset is delisted from the market immediately and the
  offer turns into history. The listing row, snapshot and install record are kept;
- if the install fails (for example a name clash waiting for overwrite confirmation), the share stays claimable;
- the sender can **cancel an unclaimed share** from My assets (delist); once claimed it can no longer be cancelled;
- to share again later, list the asset again (that creates a new snapshot and a new offer).

## Received shares

Lists targeted shares addressed to this tenant (tenant-wide ones plus the ones addressed to you). Each card shows
the sender tenant/user, the note, and whether it is still available, already claimed, or no longer available.
Opening the tab marks available offers read.

Every message can be deleted. Deleting a still-available share **ends the share**: the asset is delisted at once
and the sender sees that you deleted it (who and when); you can no longer install it. Deleting a claimed or
unavailable message only removes it from this inbox - the install record and the sender's view stay unchanged.

## My assets

Lists what you have listed. Pending entries can be withdrawn; unlisted ones can be deleted. A listed
entry can be delisted by your own tenant: it leaves the market, copies already installed elsewhere are
not affected, and listing it again follows the normal review policy. Deleting a listed entry directly
is refused - delist it first (or wait until a targeted share is claimed / cancelled).

## The remote market

Grouped by peer site, with a tag on each site saying whether pulling from it is immediately usable or still
needs platform review. When the platform has not opened the remote market for this tenant, the tab is
empty and explains why.

## You cannot see the asset you want

Tell the two cases apart: an empty local market usually means "either it is already installed, or the
provider has not passed platform review yet"; an empty remote market means it is not opened, or that site
has nothing to pull.
