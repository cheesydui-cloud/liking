package version

// Version is the panel/agent release string. Install and hello frames report it.
const Version = "0.15.5"

// VersionMarkerPrefix is searched for in the agent file. A bare version is not
// enough: the linker glues adjacent rodata, so v0.3.0's only copy of "0.3.0"
// was the tail of "sse20.3.0". The boundary check then rejected the real binary
// and one-click upgrade refused to send it.
const VersionMarkerPrefix = "liking-version="

// VersionMarker is one string literal. A const concatenation can be split, and
// then the agent file would not contain the bytes the panel looks for.
const VersionMarker = "liking-version=0.15.5"

// linkedMarker is read at init so the linker keeps VersionMarker in every
// binary that imports this package. A const-only use can be folded away.
var linkedMarker = VersionMarker

func init() {
	if VersionMarker != VersionMarkerPrefix+Version {
		panic("version marker drifted from Version")
	}
	if len(linkedMarker) == 0 {
		panic("empty version marker")
	}
}

// v0.15.0: Tailscale node type, phase 1 — an instance can run as a
// Tailscale exit node against a self-hosted Headscale control server
// (pinned to the 0.29.x API; all calls converge in internal/headscale).
// Users register devices (desktop pre-auth key command, mobile auth-id
// approval), pick the exit inside the official app, and are billed
// per device from the exit's tailscaled peer counters through the
// stats-frame + cursor machinery (first sight is a baseline only —
// a TS client's billed total spans devices and is never split by
// guessing; unmapped peers are billed to nobody). Entitlement loss
// expires devices (re-registration required after renewal, stated in
// the portal), a per-user device limit (default 3) expires the newest
// excess, and the phase-1 ACL lets panel users reach only
// autogroup:internet. Creation is gated by the tailscale_enabled gray
// switch (default off, create only); an exit may not share a machine
// with the Headscale control server. Tailscale never enters a
// subscription format. Migration 0038 is additive only (ts_users /
// ts_devices); v0.14.1 opens the migrated DB unchanged.
//
// v0.14.1: hotfix — the server binary now embeds the IANA tz database
// (_ "time/tzdata" in cmd/server). The production image is FROM
// scratch and ships no /usr/share/zoneinfo, so time.LoadLocation
// failed for every named zone and PUT /api/settings rejected every
// save that carried a timezone with 「时区无效」 — no panel setting
// could be changed at all in the Docker install (host runs were fine,
// which is why drills missed it). No schema or behaviour changes.
//
// v0.14.0: WG rework phase 2 — per-user endpoint override and the
// package usage guide. clients.wg_dial_host (migration 0037, additive)
// holds one user's own front/relay address for one WG node: admin
// ("专属连接地址") and user ("前置地址") write the same field, and
// WGEndpoint resolves it ahead of the instance public address in all
// four client outputs (URI / Clash / sing-box / .conf), so a
// subscription refresh never washes it out and clearing restores the
// default byte-for-byte. packages.user_guide (same migration) is the
// user-visible usage guide, strictly separate from the admin-only
// remark: it renders live in the portal (subscribe page + my-nodes)
// and as a "# " comment header in generated .conf files, assembled at
// generation time through one path for all four conf call sites;
// subscription formats carry no text. With no override and no guide,
// every output is byte-identical to v0.13.0, and v0.13.0 reads the
// migrated DB unchanged (rollback-verified).
//
// v0.13.0: the WireGuard product rework — the forced dual-machine model
// (entry + home exit) is retired and WG becomes a single-machine
// direct-exit node: the node lives on one instance, users connect to
// that instance, traffic leaves through its own default route
// (DirectConfig: per-interface rp_filter=2, source-scoped MASQUERADE,
// no policy routing, no machine-wide rp_filter zeroing; the agent
// restores the system rp_filter default on machines left with no WG
// tunnels, repairing what the old hub PostUp zeroed). Settings gain
// the wg_mode=direct mark — unmarked legacy rows generate no config
// and are downed as leftovers, never silently run as direct. Creation
// is gated by the wg_direct_enabled gray switch (default off, create
// only). Dual-machine surface deleted end to end (HubConfig /
// HomeConfig / exit keys & fields / wgdial policy machinery / exit
// uninstall & delete guards / exit_conf API field). Accounting: the
// exclusion-claim fallback is closed site-wide — a peer the three
// match levels cannot name is billed to nobody and surfaces as
// "unmatched" in WGStats. The wgdial dial-state piece (learned
// endpoint restore after wg-quick bounces) is kept: a v0.13.0 drill
// verified syncconf itself keeps learned endpoints. No schema changes
// (wg_mode and wg_direct_enabled are settings keys).
//
// v0.12.0: the admin self-use release — the top-right capsule becomes
// 「管理员自用」 (user view kept as a secondary menu item). Personal
// list mode replaces the admin's legacy "empty starred = everything"
// rule: the list IS the subscription, an empty list is an empty
// subscription, and the first switch imports exactly what the real
// subscription pipeline produced (reconciled in tests). The picker is
// pool → assign, grouped by instance, unavailable nodes listed with
// their reason on the row. kids runs standalone and is consumed only
// through its subscription URL (settings field, 10-minute sync,
// failure keeps the last snapshot): external nodes join the list with
// a kids badge, merge into URI output verbatim and into Clash /
// sing-box by conversion, never enter liking traffic or billing, and
// show no latency. Admins can open their own Transit page and
// create/probe their own forwards (other users' forwards untouched);
// the personal transit page gains a topology view drawn from the
// automatic per-hop probe samples (no sample = 未测, never invented).
// No schema changes: list and kids snapshot live in settings keys.
//
// v0.11.0: the optimization-scan release — all 20 scan items plus the
// two incidental bugs (phantom loadMetrics call on the servers page,
// certificate "Infinity days" on the settings page). Hot paths gain
// indexes (migration 0035) and batch loaders; traffic detail is kept
// 13 months with monthly rollups kept forever (migration 0036, totals
// unchanged); polling is throttled and the inbound list ships slim
// settings with an on-demand detail endpoint; the app gzips its own
// responses; fonts are re-sliced by frequency; dead code and kit shim
// files are removed; big files split by domain. Agent side: committed
// stats-state flushes are throttled (pending frames still write
// immediately) and core logs rotate in the watchdog loop.
//
// v0.10.1: hotfix — DayLines legend swatches were dyed by the global
// bar-chart skin (up orange / down grey) while the lines are up green /
// down orange-red, so the subscribe chart legend labelled the lines
// backwards. Curve legend now uses --color-ok/--color-down; DayBars
// unchanged. No backend or schema changes.
//
// v0.10.0: user portal redesign per the approved mockups — the
// subscriber pages (My / MyNodes / user-built Transit) get the
// charcoal-bordered compact cards, status pills and 44px actions;
// the subscribe traffic chart stays the existing DayLines dual-line
// component inside the new card shell. The nodes page is NOT opened
// to subscribers (RequireAdmin guard unchanged). Admin nodes header
// stats split uninstalled / over-quota out of the offline bucket and
// the online-rate denominator excludes disabled nodes, matching the
// servers page. No backend or schema changes.
//
// v0.9.1: mobile overhaul — the empty toast layer no longer swallows
// taps (it stretched over the whole phone screen), touch targets are
// unified at 40–44px in one end-of-file mobile section that outranks
// the legacy skins, the topbar gains a mobile command-palette entry,
// todo rows wrap instead of crushing their text, squished 2px topbar
// icons render again, the node copy button is never clipped by its
// own row, and server cards drop the reserved alert placeholder
// (card height 477→418px). No backend or schema changes.
//
// v0.8.0: refactor stage 4 (wrap-up) — remaining pages tokenized,
// half-pixel font sizes folded into the token scale, accessibility
// fixes (cmdk focus ring, Esc handling, aria-sort), the network page
// regains its sync-all / upgrade-all header actions, and RELEASING.md
// codifies the release process. No backend or schema changes.
//
// v0.9.0: split the combined network page back into standalone
// Servers/Nodes pages (/network redirects), a 5-minute scheduled
// prober for transit chains and nodes (one settings switch, offline
// hops/nodes recorded down, UDP-only and disabled nodes skipped,
// WireGuard stays manual), and a content audit pass fixing the
// cross-page number mismatches it found. No schema changes.
//
// v0.8.1: audit-fix release — all 15 P1 findings from the v0.8.0
// full-repo audit fixed (WG reset under-billing, stats-ack traffic
// cursor, transactional multi-writes, settings save errors, todo
// deep-link/avg/staleness, frontend races), top-5 optimizations
// (font splitting, route lazy-loading, settings cache, enforce
// de-duplication, probe-todo cache), compact 4-up cards with charcoal
// borders on all card pages, sidebar instance/node entries restored,
// and dismissible duty-desk todos (migration 0033, add-only).
