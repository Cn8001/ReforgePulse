// Package memtest checks the memory Windows can give it without a restart.
// Every pattern is written from many cores at once, so the memory controller
// is as busy as a heavy build makes it, then read back: a word that changed
// is an error. Memory Windows keeps for itself stays out of reach, which is
// why MemTest86 from USB still has the last word.
//
// A wrong word is read and computed a second time at once. The first read
// brought its cache line in, so the second comes from that copy: still wrong
// means the memory side delivered a bad value, right means the core misjudged
// it. That split keeps a faulty processor from passing for faulty RAM.
package memtest

import (
	"context"
	"fmt"
	"runtime"
	"runtime/debug"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cn8001/reforgepulse/internal/domain"
)

// Deps are what the test needs from the machine.
type Deps struct {
	Memory func(ctx context.Context) (total, free uint64, err error) // installed and free physical memory
}

// headroom stays free so Windows does not page the test out, which would
// test the drive instead of the RAM.
const headroom = 1 << 30

const (
	minBytes = 16 << 20
	chunk    = 1 << 18 // words per unit of work: 2 MB, small enough to cancel quickly
	maxShown = 20
)

type Engine struct {
	d         Deps
	cpus      int
	headroom  uint64
	now       func() time.Time
	afterFill func(mem []uint64)     // lets a test break a word between writing and reading
	load      func(p *uint64) uint64 // the second look at a wrong word
}

// New takes the second look with an atomic load, so the compiler reads the
// word again instead of reusing the value it already has.
func New(d Deps) *Engine {
	return &Engine{d: d, cpus: runtime.NumCPU(), headroom: headroom, now: time.Now, load: atomic.LoadUint64}
}

// counts are one pattern's wrong words, by what the second look found.
type counts struct{ stored, transient int }

// pattern is one way of filling memory. word must depend only on the index
// and the pass's seed, so every core can write and check its own part.
type pattern struct {
	name   string
	word   func(i, seed uint64) uint64
	invert bool // its check writes the inverted word back, for the inverted check after it
}

// Each pattern catches a different fault: stuck bits (solid), bits that
// leak into their neighbours (checkerboard), address lines that alias two
// places (own address), and anything else (random, then inverted in place,
// so every bit is read in both states).
var patterns = []pattern{
	{name: "Solid zeros", word: func(uint64, uint64) uint64 { return 0 }},
	{name: "Solid ones", word: func(uint64, uint64) uint64 { return ^uint64(0) }},
	{name: "Checkerboard", word: func(i, _ uint64) uint64 {
		if i&1 == 0 {
			return 0xAAAAAAAAAAAAAAAA
		}
		return 0x5555555555555555
	}},
	{name: "Own address", word: func(i, seed uint64) uint64 { return i ^ seed }},
	{name: "Random", word: func(i, seed uint64) uint64 { return mix(i + seed) }, invert: true},
}

// inverted is checked after the random pattern was read and inverted in the
// same sweep, the moving-inversions step of classic memory testers.
var inverted = pattern{name: "Random, inverted", word: func(i, seed uint64) uint64 { return ^mix(i + seed) }}

// RunMemory tests percent of the free memory, passes times over, from cores
// cores at once; 0 means every core. Fewer cores keep the processor cool
// and below its highest boost, so a fault it shows is more likely the RAM's.
func (e *Engine) RunMemory(ctx context.Context, percent, passes, cores int, report func(float64, string)) (domain.MemoryTest, error) {
	if percent < 10 || percent > 90 {
		return domain.MemoryTest{}, fmt.Errorf("%d%% of free memory is outside 10 to 90", percent)
	}
	if passes < 1 || passes > 20 {
		return domain.MemoryTest{}, fmt.Errorf("%d passes is outside 1 to 20", passes)
	}
	if cores < 0 {
		return domain.MemoryTest{}, fmt.Errorf("%d cores is not a core count", cores)
	}
	if cores == 0 || cores > e.cpus {
		cores = e.cpus
	}
	total, free, err := e.d.Memory(ctx)
	if err != nil {
		return domain.MemoryTest{}, fmt.Errorf("read free memory: %w", err)
	}
	var size uint64
	if free > e.headroom {
		size = (free - e.headroom) * uint64(percent) / 100
	}
	size -= size % (chunk * 8)
	if size < minBytes {
		return domain.MemoryTest{}, fmt.Errorf("only %d MB of memory is free, too little to test", free>>20)
	}

	t := domain.MemoryTest{Bytes: size, TotalPhys: total, FreePhys: free, Cores: cores}
	start := e.now()
	mem := make([]uint64, size/8)
	defer debug.FreeOSMemory() // hand the memory back at once, not at the next collection
	found := make([]counts, len(patterns)+1)
	steps := float64(passes * (len(patterns) + 1))
	step := 0
	for pass := 1; pass <= passes; pass++ {
		seed := mix(uint64(pass) * 0x9E3779B97F4A7C15)
		for pi, p := range patterns {
			report(float64(step)/steps, fmt.Sprintf("pass %d of %d, %s", pass, passes, p.name))
			step++
			e.sweep(ctx, cores, mem, func(i uint64) { mem[i] = p.word(i, seed) })
			if e.afterFill != nil {
				e.afterFill(mem)
			}
			var flip func(uint64, uint64) uint64
			if p.invert {
				flip = inverted.word
			}
			found[pi].add(e.check(ctx, cores, mem, p, seed, flip, pass, &t))
			if err := ctx.Err(); err != nil {
				return e.finish(t, found, start), err
			}
		}
		report(float64(step)/steps, fmt.Sprintf("pass %d of %d, %s", pass, passes, inverted.name))
		step++
		found[len(patterns)].add(e.check(ctx, cores, mem, inverted, seed, nil, pass, &t))
		if err := ctx.Err(); err != nil {
			return e.finish(t, found, start), err
		}
		t.Passes = pass
	}
	return e.finish(t, found, start), nil
}

func (c *counts) add(o counts) { c.stored += o.stored; c.transient += o.transient }

func (e *Engine) finish(t domain.MemoryTest, found []counts, start time.Time) domain.MemoryTest {
	t.Seconds = int(e.now().Sub(start).Seconds())
	for i, p := range append(append([]pattern(nil), patterns...), inverted) {
		t.Patterns = append(t.Patterns, domain.MemoryPattern{Name: p.name, Errors: found[i].stored, Transient: found[i].transient})
		t.Errors += found[i].stored
		t.Transient += found[i].transient
	}
	sort.Slice(t.First, func(i, j int) bool {
		a, b := t.First[i], t.First[j]
		return a.Pass < b.Pass || a.Pass == b.Pass && a.Offset < b.Offset
	})
	if len(t.First) > maxShown {
		t.First = t.First[:maxShown]
	}
	return t
}

// check reads every word back against the pattern and, when then is set,
// writes then's word in the same sweep. A wrong word gets a second look,
// read and computed again, before then overwrites it.
func (e *Engine) check(ctx context.Context, cores int, mem []uint64, p pattern, seed uint64, then func(uint64, uint64) uint64,
	pass int, t *domain.MemoryTest) counts {
	var mu sync.Mutex
	var total counts
	e.sweepChunks(ctx, cores, len(mem), func(lo, hi int) {
		var bad counts
		var shown []domain.MemoryError
		for i := lo; i < hi; i++ {
			want, got := p.word(uint64(i), seed), mem[i]
			if got != want {
				kind := "stored"
				if e.load(&mem[i]) == p.word(uint64(i), seed) {
					kind = "transient"
					bad.transient++
				} else {
					bad.stored++
				}
				if len(shown) < maxShown {
					shown = append(shown, domain.MemoryError{Pattern: p.name, Pass: pass, Kind: kind, Offset: uint64(i) * 8,
						Want: fmt.Sprintf("0x%016X", want), Got: fmt.Sprintf("0x%016X", got), Bits: fmt.Sprintf("0x%016X", want^got)})
				}
			}
			if then != nil {
				mem[i] = then(uint64(i), seed)
			}
		}
		if bad.stored+bad.transient == 0 {
			return
		}
		mu.Lock()
		total.add(bad)
		if len(t.First) < maxShown*4 { // enough to sort the earliest out of, bounded however bad the RAM is
			t.First = append(t.First, shown...)
		}
		mu.Unlock()
	})
	return total
}

func (e *Engine) sweep(ctx context.Context, cores int, mem []uint64, set func(i uint64)) {
	e.sweepChunks(ctx, cores, len(mem), func(lo, hi int) {
		for i := lo; i < hi; i++ {
			set(uint64(i))
		}
	})
}

// sweepChunks hands chunks to every core until the memory is covered or the
// test is cancelled.
func (e *Engine) sweepChunks(ctx context.Context, cores, words int, do func(lo, hi int)) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for range max(1, cores) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				lo := int(next.Add(chunk)) - chunk
				if lo >= words {
					return
				}
				do(lo, min(lo+chunk, words))
			}
		}()
	}
	wg.Wait()
}

// mix is SplitMix64: a different, well-spread word for every index, which
// any core can recompute without the words before it.
func mix(x uint64) uint64 {
	x += 0x9E3779B97F4A7C15
	x = (x ^ x>>30) * 0xBF58476D1CE4E5B9
	x = (x ^ x>>27) * 0x94D049BB133111EB
	return x ^ x>>31
}
