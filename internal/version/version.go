package version

// Version is the panel/agent release string. Install and hello frames report it.
const Version = "0.5.0"

// VersionMarkerPrefix is searched for in the agent file. A bare version is not
// enough: the linker glues adjacent rodata, so v0.3.0's only copy of "0.3.0"
// was the tail of "sse20.3.0". The boundary check then rejected the real binary
// and one-click upgrade refused to send it.
const VersionMarkerPrefix = "liking-version="

// VersionMarker is one string literal. A const concatenation can be split, and
// then the agent file would not contain the bytes the panel looks for.
const VersionMarker = "liking-version=0.5.0"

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

// v0.5.0: refactor stage 1 (design system) — single token system in
// web/src/tokens.css, component kit under web/src/components/kit, and the
// five card pages reassembled from kit components. No visual redesign,
// no backend or data changes.
