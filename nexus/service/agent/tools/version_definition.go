package tools

// Shared shape for the three **directory-snapshot** version domains (agents / skills / custom tools).
//
// Flow versions live in database columns, so reading one is a row read (see FlowVersionDefinition). The other three
// freeze a directory: the version row carries the metadata and a *manifest* (path / size / sha256), while the bodies live
// in versions/<kind>/<name>/v<n>/. A read tool therefore has to answer two questions - "which files did this version
// freeze" and "what is in this one" - which is what the types below are for.
//
// Why the manifest is sent rather than every body: an agent version can carry a dozen private skills and a skill version
// its whole references/ tree. Dumping all of it into a tool result pushes out the thing the caller actually wanted to
// compare. The default is the entry file (AGENT.md / SKILL.md / TOOL.json); anything else is one more call with `file`.

// VersionFile is one manifest entry of a frozen version: the relative path inside the version directory and its size.
//
// The digest is deliberately not exposed: it answers "did the bytes change", which matters to packaging and not to a
// reader comparing two definitions.
type VersionFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// VersionToolDep is one declared tool dependency frozen in a version (type = group / tool, ref = the ref itself).
//
// It is part of the definition, not a grant: a release freezes it and loading a version writes it back, so a reader that
// omits it describes a version whose tools never arrive at run time.
type VersionToolDep struct {
	Type string `json:"type"`
	Ref  string `json:"ref"`
}

// MaxVersionFileBytes caps the file body one read_*_version call returns.
//
// The version domain is text (AGENT.md, SKILL.md, scripts), so a file above this is almost always an artefact someone
// dropped into the directory during a release - and a truncated answer with `truncated: true` is still useful, whereas a
// silently oversized one is not.
const MaxVersionFileBytes = 32 * 1024
