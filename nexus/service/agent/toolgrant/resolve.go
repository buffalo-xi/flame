package toolgrant

import (
	"fmt"
	"sort"
	"strings"

	"flame/nexus/shared/models"
)

// DefaultMaxTools is the cap on how many tools end up bound (beyond it the list is truncated with a warning).
//
// It mirrors shared/agentconfig's code fallback and the seeded system row (platform/sql/zz_limit_defaults.sql). It is
// sized above the worst case one run can reach: the supervisor's 20 resident tools plus every shipped on-demand group
// (72; flow-admin alone is 20) is 92, so a cap below 92 truncates a group the skill was activated for. 200 leaves room
// for the next groups; the cap is a safety net - what actually costs is the context budget of the schemas a run
// activates.
const DefaultMaxTools = 200

// VisibleSkill is a skill **activated in this run** (the model read its body with use_skill; supplied by the caller to avoid an import
// cycle with the skills package).
// A mere binding does not count: a binding only decides whether the skill gets an entry in the system prompt, and produces no tool
// candidates.
type VisibleSkill struct {
	ID   string
	Name string
	// Deps is the snapshot of the tool dependencies the skill declared at activation time (in a production run it comes from the
	// current version, see skillManager.Get).
	//
	// nil = the caller supplied no snapshot -> fall back to querying skill_tool_grants (admin preview, the legacy criterion without a
	// version system);
	// non-nil (an empty slice included) = authoritative snapshot: the live table is not read once the version declares no
	// dependencies.
	// The distinction matters - freezing only the display (read_skill's tool_deps) without freezing what takes effect would let a
	// dependency added in the draft light up in production, so the freeze would not be deep enough.
	Deps []string
}

// ResolveResult is the resolution result (usable for runtime binding, UI preview and auditing at once).
type ResolveResult struct {
	AgentID string `json:"agent_id"`
	// Unrestricted mirrors agents.tools_unrestricted: with it on, a dependency an activated skill declares joins
	// without the allow filter (deny still vetoes and the tenant policy still applies - see Resolver.Unrestricted).
	// It is carried on the result so the admin preview can describe how the agent was configured.
	Unrestricted  bool       `json:"unrestricted"`
	Degraded      bool       `json:"degraded"`      // candidates empty -> every allow grant is ineffective (spinning)
	RequiredRefs  []string   `json:"required_refs"` // must be imported (expanded tool refs)
	AllowRefs     []string   `json:"allow_refs"`
	DenyRefs      []string   `json:"deny_refs"`
	CandidateRefs []string   `json:"candidate_refs"` // tools declared by visible skills (expanded)
	FinalRefs     []string   `json:"final_refs"`     // the tool refs that take effect
	FinalNames    []string   `json:"final_names"`    // the corresponding LLM tool names
	FinalTools    []ToolInfo `json:"final_tools"`
	// Warnings are shown to an operator (admin preview) and relayed by the model; English for the same reason as
	// AgentGrantView.Note: resolution happens inside a run, with no caller language in hand.
	Warnings []string `json:"warnings"`
	// Declined lists the tool dependencies that skills activated in this run declared and did NOT get, with the
	// reason. It is the model-facing half of "the grant table is the only source": a SKILL.md body tells the model
	// to call create_flow, and a tool that is silently absent makes it retry, invent arguments, or claim it did
	// something it never did. The agent side renders this into the system prompt (agentImpl.capabilityNotes), so
	// the copy is English.
	Declined []DeclinedRef `json:"declined_refs,omitempty"`

	// The next two are filled in by the admin preview only: with no grants configured (and unrestricted off) the runtime does not use
	// this result at all - the built-in super agent holds all built-in tools by default, and other agents bind none. The preview has to
	// show that faithfully.
	NoGrants       bool `json:"no_grants"`       // true = no grant item configured
	BuiltinDefault bool `json:"builtin_default"` // true = the built-in super agent's default all-on (every built-in tool)
}

// DeclinedRef is one dependency a skill declared that did not take effect.
//
// It is reported per **ref** (the unit a skill declares) rather than per tool, so the note stays readable; the
// leaf tool names are attached so the model can match them against the skill body it just read.
type DeclinedRef struct {
	Ref   string `json:"ref"`             // the ref as declared (builtin:flow-admin)
	Skill string `json:"skill,omitempty"` // which activated skill declared it
	Kind  string `json:"kind"`            // DeclinedNotGranted / DeclinedDenied / DeclinedPolicyOff / DeclinedUnavailable / DeclinedTruncated
	// Reason is a short English diagnostic for the model (the prompt is English), never user-facing copy.
	Reason string   `json:"reason"`
	Tools  []string `json:"tools,omitempty"` // the leaf tool names it would have provided
}

// Declined reasons (DeclinedRef.Kind). They are kept apart because the model has to do different things:
// not_granted / denied mean "stop and ask for a grant", policy_off means "this tenant forbids the class, not this
// agent - and only a person can undo that, no tool exists for it", unavailable means "this environment cannot do it",
// truncated means "the run is too tool-heavy" - four different sentences for the user.
const (
	DeclinedNotGranted  = "not_granted" // no required / allow row covers it
	DeclinedDenied      = "denied"      // an explicit deny covers it
	DeclinedPolicyOff   = "policy_off"  // the tenant's own switch for this class of tools is off
	DeclinedUnavailable = "unavailable" // granted, but the capability / connection / endpoint is off
	DeclinedTruncated   = "truncated"   // granted, but cut by the max_tools cap
)

// The two reasons that can be attached to a single tool as well as to a ref: declinedRefs explains a declaration,
// appendUnexplained explains a tool no skill declared, and the model must read the same sentence either way.
const (
	reasonDenied    = "explicitly denied for this agent"
	reasonPolicyOff = "this tenant does not allow agents to use it; only a person can turn it back on in Settings → agent permissions - no tool can change it"
)

// declaredDep is one dependency as a skill declared it, together with the skill that declared it.
type declaredDep struct {
	skill string
	ref   string
}

// Resolver resolves an agent's final tool set.
type Resolver struct {
	Catalog       *Catalog
	Schema        string
	VisibleSkills []VisibleSkill
	// Unrestricted is the "tools are unrestricted" switch (agents.tools_unrestricted).
	// It is an attribute of the agent itself, passed in by the caller after reading the instance - the Resolver does not go to the
	// repository itself, so that "which repository to read" (irrelevant to grant resolution) is not dragged in.
	//
	// On = "do not look at allow": whatever an activated skill declares is injected. deny still applies (it is a veto), and so
	// does the tenant policy below - the switch widens the agent's own grant list, not the tenant's permissions.
	Unrestricted bool
	MaxTools     int
	// TenantPolicy reports whether the tenant allows a class of write tools (platform.tenant_settings; nil = no tenant gate,
	// which is what unit tests and the admin preview without a database use). The key comes from ToolInfo.TenantPolicy, so the
	// mapping lives next to the tool name (tools.tenantpolicy.go) rather than in a second table here.
	TenantPolicy func(key string) bool
}

// NewResolver creates a resolver (a MaxTools of 0 means DefaultMaxTools).
func NewResolver(catalog *Catalog, schema string, visible []VisibleSkill, unrestricted bool) *Resolver {
	return &Resolver{
		Catalog:       catalog,
		Schema:        schema,
		VisibleSkills: visible,
		Unrestricted:  unrestricted,
		MaxTools:      DefaultMaxTools,
	}
}

// Resolve performs the resolution:
//
//	required is always injected (the only grant that can take effect on its own);
//	candidates (tool dependencies declared by **skills activated in this run**) join unfiltered when "unrestricted" is on,
//	otherwise as candidates ∩ allow; with no candidates allow never injects anything (it only filters);
//	finally subtract deny, then apply the tenant policy, the availability filter and the budget cap.
//
// deny is a **veto**: it is subtracted from the union, required included. A deny row on a required tool means "not in this
// agent, whatever else says so"; to stop injecting a tool at all, delete the required row instead of denying it.
//
// The tenant policy (platform.tenant_settings) is a second, coarser gate: a switch that is off drops its whole class of
// write tools even when the agent was granted them. It is reported separately from deny, because the fix is different -
// "an administrator must grant it here" vs "the tenant must allow it in Settings".
func (r *Resolver) Resolve(agentID string) (*ResolveResult, error) {
	grants, err := r.Catalog.grants.ListAgentGrants(r.Schema, agentID)
	if err != nil {
		return nil, err
	}

	res := &ResolveResult{AgentID: agentID, Unrestricted: r.Unrestricted}

	refsByKind := map[string][]string{}
	for _, g := range grants {
		refsByKind[g.GrantKind] = append(refsByKind[g.GrantKind], g.Ref)
	}
	required, _, w := r.expandToolRefs(refsByKind[models.GrantKindRequired])
	res.Warnings = append(res.Warnings, w...)
	allow, _, w := r.expandToolRefs(refsByKind[models.GrantKindAllow])
	res.Warnings = append(res.Warnings, w...)
	deny, _, w := r.expandToolRefs(refsByKind[models.GrantKindDeny])
	res.Warnings = append(res.Warnings, w...)

	// Candidates: the tool dependencies of visible skills.
	// The snapshot taken at activation is preferred (in a production run = the declaration of the current version); the live table is
	// only queried when there is no snapshot.
	// A dependency is a **declaration**, part of the definition, and must follow the version; whether it can actually be called is
	// still narrowed by allow / deny above.
	candidateRaw := make([]string, 0)
	// The declaring skill is kept alongside the ref: the declined list below tells the model **who** asked for a
	// tool it does not have, and "declared by flow-authoring" is part of an actionable sentence.
	declared := make([]declaredDep, 0)
	for _, s := range r.VisibleSkills {
		if s.Deps != nil {
			for _, ref := range s.Deps {
				candidateRaw = append(candidateRaw, ref)
				declared = append(declared, declaredDep{skill: s.Name, ref: ref})
			}
			continue
		}
		list, err := r.Catalog.grants.ListSkillGrants(r.Schema, s.ID)
		if err != nil {
			return nil, err
		}
		for _, g := range list {
			candidateRaw = append(candidateRaw, g.Ref)
			declared = append(declared, declaredDep{skill: s.Name, ref: g.Ref})
		}
	}
	candidates, candOrdered, w := r.expandToolRefs(candidateRaw)
	res.Warnings = append(res.Warnings, w...)
	// Declaration order: on truncation "declared first is kept first", so alphabetical order no longer decides who gets cut
	candOrder := make(map[string]int, len(candOrdered))
	for i, ref := range candOrdered {
		candOrder[ref] = i
	}

	finalSet := map[string]bool{}
	for ref := range required {
		finalSet[ref] = true
	}

	// allow spinning: with no candidates allow takes effect in no branch - it only filters "what skills declare", and with nothing
	// declared there is nothing to filter (the unrestricted branch does not look at allow either, so it spins too).
	// Checked and warned separately, otherwise the administrator only sees "I ticked the tool but it did not take effect" with no way
	// to know why.
	if len(candidates) == 0 && len(allow) > 0 {
		res.Degraded = true
		res.Warnings = append(res.Warnings, "every allow grant of this agent has no effect in this run: no activated (use_skill) skill declares a tool dependency")
	}

	// Candidates -> effective: every declared dependency when "unrestricted" is on, otherwise only what allow covers.
	// With no candidates nothing is added and only required remains - there are exactly two ways for a tool to take effect:
	// materialise it as required, or have it declared by a skill activated in this run (and allowed, unless unrestricted).
	for ref := range candidates {
		if r.Unrestricted || allow[ref] {
			finalSet[ref] = true
		}
	}

	// deny is a veto: it subtracts from the union, required included. The required ones are remembered, because a tool
	// that vanishes without a word is what the model then retries or works around - they are reported at the end.
	deniedRequired := make([]string, 0)
	for ref := range deny {
		if required[ref] {
			deniedRequired = append(deniedRequired, ref)
		}
		delete(finalSet, ref)
	}

	// Availability filter + LLM tool names
	all, err := r.Catalog.AllTools()
	if err != nil {
		return nil, err
	}
	finalTools := make([]ToolInfo, 0, len(finalSet))
	// A required tool a deny row removed is reported like a declined dependency (see appendUnexplained): it was not
	// declared by any skill, so declinedRefs cannot see it.
	vetoed := make([]ToolInfo, 0, len(deniedRequired))
	for _, ref := range deniedRequired {
		if info, ok := all[ref]; ok {
			vetoed = append(vetoed, info)
		}
	}
	// Policy-off tools are recorded per leaf ref: declinedRefs turns them into a `policy_off` reason for the declaring
	// skill, and policyBlocked carries the tools no skill declared (a required tool) to the same note.
	policyOff := map[string]bool{}
	policyBlocked := make([]ToolInfo, 0)
	for ref := range finalSet {
		info, ok := all[ref]
		if !ok {
			res.Warnings = append(res.Warnings, "referenced tool no longer exists: "+ref)
			continue
		}
		if info.TenantPolicy != "" && r.TenantPolicy != nil && !r.TenantPolicy(info.TenantPolicy) {
			// The tenant switched this class off. It is a permission, not an environment problem, so it is checked before
			// availability: "ask your administrator to allow it" is the actionable sentence even when both are true.
			policyOff[info.Ref] = true
			policyBlocked = append(policyBlocked, info)
			res.Warnings = append(res.Warnings, "not bound in this run: "+ref+" (the tenant turned off "+info.TenantPolicy+")")
			continue
		}
		if !info.Available {
			// The reason is split by attribution (the platform has not enabled the capability / the plugin is disabled / the connection
			// is disabled / the endpoint is not exposed): one blanket "connection / endpoint not enabled" would also misreport a
			// platform gate as the tenant's own configuration problem.
			why := info.UnavailableReason
			if why == "" {
				why = "the connection or endpoint that owns this tool is not enabled"
			}
			res.Warnings = append(res.Warnings, "not bound in this run: "+ref+" ("+why+")")
			continue
		}
		finalTools = append(finalTools, info)
	}
	// The sort order is the truncation priority: required always comes first (never cut just because a skill declares many tools),
	// the rest follow the caller's VisibleSkills order (see toolctx: most recently activated skill first, so the skill the model
	// just read keeps its tools), and only then the name as a tiebreaker for determinism.
	// The old implementation truncated by **alphabetical name** - declaring a few extra tools could silently cut the ones actually in
	// use.
	rank := func(ref string) int {
		if required[ref] {
			return 0
		}
		if i, ok := candOrder[ref]; ok {
			return 1 + i
		}
		return 1 << 20
	}
	sort.Slice(finalTools, func(i, j int) bool {
		ri, rj := rank(finalTools[i].Ref), rank(finalTools[j].Ref)
		if ri != rj {
			return ri < rj
		}
		return finalTools[i].Name < finalTools[j].Name
	})

	max := r.MaxTools
	if max == 0 {
		max = DefaultMaxTools
	}
	dropped := map[string]bool{}
	if max > 0 && len(finalTools) > max {
		// Name every dropped tool, not just how many: "dropped 6" leaves an operator to guess which six, and the list is the only
		// place that answers "why is run_flow missing" without replaying the resolution by hand. The list is spelled out in full
		// (no "N more" tail) because the tool an operator is looking for is often the one a summary would cut.
		droppedRefs := make([]string, 0, len(finalTools)-max)
		for _, t := range finalTools[max:] {
			droppedRefs = append(droppedRefs, t.Ref)
			dropped[t.Ref] = true
		}
		res.Warnings = append(res.Warnings, fmt.Sprintf(
			"tool count exceeds the limit of %d; truncated by \"required first, then the most recently activated skill\" (dropped %d: %s)",
			max, len(droppedRefs), strings.Join(droppedRefs, ", ")))
		finalTools = finalTools[:max]
	}

	// Post-check (the one absolute rule): anything a deny row covers is removed, however it got into the set. The
	// subtraction above already did it, so this pass is a net rather than the rule - it must drop, never widen.
	bound := make(map[string]bool, len(finalTools))
	checked := make([]ToolInfo, 0, len(finalTools))
	for _, t := range finalTools {
		if deny[t.Ref] {
			vetoed = append(vetoed, t)
			res.Warnings = append(res.Warnings, "dropped a tool a deny row vetoes: "+t.Ref)
			continue
		}
		bound[t.Ref] = true
		checked = append(checked, t)
	}
	finalTools = checked

	res.Declined = r.declinedRefs(declared, required, allow, deny, policyOff, bound, dropped)
	res.Declined = appendUnexplained(res.Declined, vetoed, policyBlocked)

	res.RequiredRefs = sortedKeys(required)
	res.AllowRefs = sortedKeys(allow)
	res.DenyRefs = sortedKeys(deny)
	res.CandidateRefs = sortedKeys(candidates)
	res.FinalTools = finalTools
	for _, t := range finalTools {
		res.FinalRefs = append(res.FinalRefs, t.Ref)
		res.FinalNames = append(res.FinalNames, t.Name)
	}
	return res, nil
}

// declinedRefs reports the dependencies that did not light up: per ref (the unit a skill declares), with the leaf
// names attached so the model can match them against the skill body it just read. A ref that lit up at all is
// skipped - a partly available group is not "unavailable", and its missing members are already named in the
// warnings.
//
// Reasons are split because the model has to act differently: not_granted / denied means "stop and ask for a
// grant", policy_off means "the tenant must allow this class of writes", unavailable means "this environment cannot
// do it", truncated means "this run is too tool-heavy".
func (r *Resolver) declinedRefs(deps []declaredDep, required, allow, deny, policyOff, bound, dropped map[string]bool) []DeclinedRef {
	out := make([]DeclinedRef, 0)
	seen := make(map[string]bool, len(deps))
	for _, dep := range deps {
		if seen[dep.ref] {
			// The same ref may be declared by several activated skills; one line per ref by design.
			continue
		}
		seen[dep.ref] = true

		leaves, err := r.Catalog.ToolsOfRef(dep.ref)
		if err != nil || len(leaves) == 0 {
			continue // a dangling ref is already reported by expandToolRefs
		}
		names := make([]string, 0, len(leaves))
		live, authorized, denied, blocked, cut := 0, 0, 0, 0, 0
		unavailable := ""
		for _, t := range leaves {
			names = append(names, t.Name)
			if required[t.Ref] || allow[t.Ref] {
				authorized++
			}
			if bound[t.Ref] {
				live++
			}
			if deny[t.Ref] {
				denied++
			}
			if policyOff[t.Ref] {
				blocked++
			}
			if dropped[t.Ref] {
				cut++
			}
			if !t.Available && unavailable == "" {
				unavailable = t.UnavailableReason
			}
		}
		if live > 0 {
			continue
		}
		item := DeclinedRef{Ref: dep.ref, Skill: dep.skill, Tools: names}
		switch {
		case denied > 0:
			item.Kind, item.Reason = DeclinedDenied, reasonDenied
		case !r.Unrestricted && authorized == 0:
			// With the switch on there is no allow requirement, so "not granted" cannot happen; what is left is the
			// vote of the tenant policy or the environment.
			item.Kind = DeclinedNotGranted
			item.Reason = "not granted to this agent; an administrator must grant it in the agent's tool permissions"
		case blocked > 0:
			item.Kind, item.Reason = DeclinedPolicyOff, reasonPolicyOff
		case unavailable != "":
			item.Kind, item.Reason = DeclinedUnavailable, "granted but unavailable in this environment: "+unavailable
		case cut > 0:
			item.Kind, item.Reason = DeclinedTruncated, "granted but dropped by the tool cap (max_tools)"
		default:
			continue
		}
		out = append(out, item)
	}
	return out
}

// appendUnexplained adds a line for a tool that was dropped without any skill declaring it (a required tool vetoed by
// deny, or one the tenant policy switched off). declinedRefs explains the declared ones at ref level; without this the
// model would see those tools silently vanish between two rounds.
func appendUnexplained(out []DeclinedRef, vetoed, policyBlocked []ToolInfo) []DeclinedRef {
	if len(vetoed) == 0 && len(policyBlocked) == 0 {
		return out
	}
	covered := make(map[string]bool, len(out))
	for _, d := range out {
		for _, name := range d.Tools {
			covered[name] = true
		}
	}
	add := func(t ToolInfo, kind, reason string) {
		if covered[t.Name] {
			return
		}
		out = append(out, DeclinedRef{Ref: t.Ref, Kind: kind, Reason: reason, Tools: []string{t.Name}})
	}
	for _, t := range vetoed {
		add(t, DeclinedDenied, reasonDenied)
	}
	for _, t := range policyBlocked {
		add(t, DeclinedPolicyOff, reasonPolicyOff)
	}
	return out
}

// expandToolRefs expands a list of refs into a de-duplicated set of "tool refs" and collects warnings (missing / illegal references).
// The second return value is the **declaration order** list (de-duplicated), used to rank truncation priority.
func (r *Resolver) expandToolRefs(refs []string) (map[string]bool, []string, []string) {
	out := map[string]bool{}
	ordered := make([]string, 0, len(refs))
	warnings := make([]string, 0)
	for _, ref := range refs {
		if err := ValidateRef(ref, true); err != nil {
			warnings = append(warnings, "ignoring an invalid ref "+ref+": "+err.Error())
			continue
		}
		list, err := r.Catalog.ToolsOfRef(ref)
		if err != nil {
			warnings = append(warnings, "failed to expand ref "+ref+": "+err.Error())
			continue
		}
		if len(list) == 0 {
			warnings = append(warnings, "ref matches no tools (it may have been deleted): "+ref)
			continue
		}
		for _, t := range list {
			if out[t.Ref] {
				continue
			}
			out[t.Ref] = true
			ordered = append(ordered, t.Ref)
		}
	}
	return out, ordered, warnings
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
