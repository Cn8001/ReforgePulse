package domain

// MemoryTest is one run of the in-app memory test. It covers only the
// memory Windows could give it, so a clean run lowers the odds of a RAM
// fault without ruling one out.
type MemoryTest struct {
	Bytes     uint64          `json:"bytes"`     // how much was tested
	TotalPhys uint64          `json:"totalPhys"` // installed memory Windows sees
	FreePhys  uint64          `json:"freePhys"`  // free when the test started
	Passes    int             `json:"passes"`    // passes finished
	Seconds   int             `json:"seconds"`
	Errors    int             `json:"errors"` // words that read back wrong, over every pass
	Patterns  []MemoryPattern `json:"patterns"`
	First     []MemoryError   `json:"first"` // the first wrong words, enough to see a pattern
}

// MemoryPattern is how one pattern did over every pass.
type MemoryPattern struct {
	Name   string `json:"name"`
	Errors int    `json:"errors"`
}

// MemoryError is one word that read back wrong. Bits is Want xor Got as hex,
// so a single flipping bit stands out.
type MemoryError struct {
	Pattern string `json:"pattern"`
	Pass    int    `json:"pass"`
	Offset  uint64 `json:"offset"` // bytes from the start of the tested memory
	Want    string `json:"want"`
	Got     string `json:"got"`
	Bits    string `json:"bits"`
}
