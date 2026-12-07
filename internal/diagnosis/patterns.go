package diagnosis

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/cn8001/reforgepulse/internal/domain"
)

// A degraded CPU or bad RAM often leaves no WHEA record at all: desktop
// memory has no ECC to notice, and a core that decodes an instruction wrong
// does not know it did. The blue screens' own parameters still say a lot.

// statusIllegalInstruction is the exception a processor raises when it
// cannot decode an instruction. Windows' own kernel code decodes fine on
// every other PC, so on one PC it mostly means that processor misread it.
const statusIllegalInstruction = 0xC000001D

// exceptionCodes are the stop codes whose first parameter is the exception
// and second the address of the instruction that raised it.
var exceptionCodes = map[string]bool{"0x1E": true, "0x3B": true, "0x7E": true, "0x8E": true, "0x1000007E": true, "0x1000008E": true}

// addressParam is, for other stop codes, which parameter holds the address
// of the faulting instruction.
var addressParam = map[string]int{"0x50": 2, "0xA": 3, "0xD1": 3}

// kernelSpace is where Windows loads its kernel and drivers; a parameter
// below it is a code or a count, not an instruction.
const kernelSpace = 0xFFFF800000000000

// sameSpotMin is how many blue screens must share an instruction before it
// counts: three landing on one of 4096 page offsets by chance stays rare
// even over dozens of crashes.
const sameSpotMin = 3

// spot is one instruction, named by its offset in its 4 KB page. Windows
// loads the kernel and drivers at a new base on every boot, but always page
// aligned, so the offset stays the same while the address does not.
type spot struct {
	Offset  uint64
	N       int
	Illegal int // how many of them were illegal-instruction exceptions
}

// stopPattern is what the blue screens say beyond their codes.
type stopPattern struct {
	Total    int
	Distinct int
	Illegal  int    // illegal-instruction exceptions
	Spots    []spot // instructions that failed at least sameSpotMin times, most first
}

func patternOf(bugchecks []domain.CrashEvent) stopPattern {
	p := stopPattern{Total: len(bugchecks)}
	codes := map[string]bool{}
	spots := map[uint64]*spot{}
	for _, b := range bugchecks {
		codes[b.Detail] = true
		addr, illegal := faultAddress(b)
		if illegal {
			p.Illegal++
		}
		if addr < kernelSpace {
			continue
		}
		s := spots[addr&0xFFF]
		if s == nil {
			s = &spot{Offset: addr & 0xFFF}
			spots[s.Offset] = s
		}
		s.N++
		if illegal {
			s.Illegal++
		}
	}
	p.Distinct = len(codes)
	for _, s := range spots {
		if s.N >= sameSpotMin {
			p.Spots = append(p.Spots, *s)
		}
	}
	sort.Slice(p.Spots, func(i, j int) bool { return p.Spots[i].N > p.Spots[j].N })
	return p
}

// faultAddress is the address of the instruction a blue screen blames, 0
// when its parameters do not name one, and whether the processor refused
// that instruction as illegal.
func faultAddress(b domain.CrashEvent) (uint64, bool) {
	if exceptionCodes[b.Detail] {
		code, ok := param(b, 0)
		addr, _ := param(b, 1)
		// 0x1E sign-extends the exception to 64 bits.
		return addr, ok && uint32(code) == statusIllegalInstruction
	}
	if i, ok := addressParam[b.Detail]; ok {
		addr, _ := param(b, i)
		return addr, false
	}
	return 0, false
}

func param(b domain.CrashEvent, i int) (uint64, bool) {
	if i >= len(b.Params) {
		return 0, false
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(b.Params[i]), "0x"), 16, 64)
	return n, err == nil
}

// varied is when the codes are too many to be one bad driver: a driver
// bug fails the same way, an unstable part fails wherever it is used.
func (p stopPattern) varied() bool { return p.Total >= 5 && p.Distinct >= 4 }

// illegalSpot is the most repeated instruction the processor called illegal.
func (p stopPattern) illegalSpot() (spot, bool) {
	for _, s := range p.Spots {
		if s.Illegal >= sameSpotMin {
			return s, true
		}
	}
	return spot{}, false
}

// codeSpot is the most repeated instruction that failed for other reasons:
// one piece of code failing the same way, which a driver bug does.
func (p stopPattern) codeSpot() (spot, bool) {
	for _, s := range p.Spots {
		if s.Illegal < sameSpotMin {
			return s, true
		}
	}
	return spot{}, false
}

func (s spot) String() string {
	return fmt.Sprintf("offset 0x%03X ×%d", s.Offset, s.N)
}

// latestCheck is the newest saved result of a check, if any.
func latestCheck(checks []domain.CheckResult, name string) (domain.CheckResult, bool) {
	var best domain.CheckResult
	found := false
	for _, c := range checks {
		if c.Name == name && (!found || c.At.After(best.At)) {
			best, found = c, true
		}
	}
	return best, found
}
