package domain

// MemoryTest is one run of the in-app memory test. It covers only the
// memory Windows could give it, so a clean run lowers the odds of a RAM
// fault without ruling one out.
//
// A wrong word is looked at twice. Stored errors were still wrong on the
// second look: the memory side (a RAM cell, an XMP profile, the memory
// controller) handed the core a bad value. Transient errors were right on
// the second look: the core misread or miscomputed it, which points at the
// processor instead.
type MemoryTest struct {
	Bytes     uint64          `json:"bytes"`     // how much was tested
	TotalPhys uint64          `json:"totalPhys"` // installed memory Windows sees
	FreePhys  uint64          `json:"freePhys"`  // free when the test started
	Cores     int             `json:"cores"`     // how many cores wrote and read at once
	Passes    int             `json:"passes"`    // passes finished
	Seconds   int             `json:"seconds"`
	Errors    int             `json:"errors"`    // stored errors over every pass
	Transient int             `json:"transient"` // wrong once, right on the second look
	Patterns  []MemoryPattern `json:"patterns"`
	First     []MemoryError   `json:"first"` // the first wrong words, enough to see a pattern
}

// Memory test exit codes, as saved with the result. The scan reads them:
// a memory-side fault counts against the RAM, a misjudged value against the
// processor.
const (
	MemoryClean     = 0
	MemoryStored    = 1 // a word was still wrong on the second look
	MemoryTransient = 2 // words were wrong only on the first look
)

// MemoryPattern is how one pattern did over every pass.
type MemoryPattern struct {
	Name      string `json:"name"`
	Errors    int    `json:"errors"`
	Transient int    `json:"transient"`
}

// MemoryError is one word that read back wrong. Bits is Want xor Got as hex,
// so a single flipping bit stands out.
type MemoryError struct {
	Pattern string `json:"pattern"`
	Pass    int    `json:"pass"`
	Kind    string `json:"kind"`   // stored or transient
	Offset  uint64 `json:"offset"` // bytes from the start of the tested memory
	Want    string `json:"want"`
	Got     string `json:"got"`
	Bits    string `json:"bits"`
}
