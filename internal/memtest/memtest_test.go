package memtest

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
)

func engine(free uint64) *Engine {
	e := New(Deps{Memory: func(context.Context) (uint64, uint64, error) { return 64 << 30, free, nil }})
	e.headroom = 0
	e.cpus = 8
	return e
}

func noReport(float64, string) {}

func TestEngine_CleanMemoryPassesEveryPattern(t *testing.T) {
	// Arrange
	e := engine(64 << 20)

	// Act
	got, err := e.RunMemory(context.Background(), 50, 2, 0, noReport)

	// Assert
	if err != nil || got.Errors+got.Transient != 0 || got.Passes != 2 || got.Bytes != 32<<20 || got.Cores != 8 {
		t.Fatalf("result = %+v, %v", got, err)
	}
	if len(got.Patterns) != len(patterns)+1 {
		t.Fatalf("patterns = %+v", got.Patterns)
	}
}

func TestEngine_UsesTheChosenCoresAndNoMoreThanThereAre(t *testing.T) {
	// Arrange
	e := engine(32 << 20)

	// Act
	two, errTwo := e.RunMemory(context.Background(), 50, 1, 2, noReport)
	many, errMany := e.RunMemory(context.Background(), 50, 1, 64, noReport)
	_, negative := e.RunMemory(context.Background(), 50, 1, -1, noReport)

	// Assert
	if errTwo != nil || two.Cores != 2 || errMany != nil || many.Cores != 8 {
		t.Fatalf("cores = %d and %d, errors %v %v", two.Cores, many.Cores, errTwo, errMany)
	}
	if negative == nil {
		t.Fatal("a negative core count was accepted")
	}
}

func TestEngine_AWordStillWrongOnTheSecondLookIsStored(t *testing.T) {
	// Arrange: bit 3 of word 1000 flips after every fill.
	e := engine(32 << 20)
	e.afterFill = func(mem []uint64) { mem[1000] ^= 1 << 3 }

	// Act
	got, err := e.RunMemory(context.Background(), 50, 1, 0, noReport)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if got.Errors != len(patterns) || got.Transient != 0 { // every pattern sees it; the inverted check reads a word the random check rewrote
		t.Fatalf("stored = %d, transient = %d: %+v", got.Errors, got.Transient, got.Patterns)
	}
	first := got.First[0]
	if first.Offset != 8000 || first.Bits != "0x0000000000000008" || first.Pass != 1 || first.Kind != "stored" {
		t.Fatalf("first = %+v", first)
	}
}

func TestEngine_AWordRightOnTheSecondLookIsTransient(t *testing.T) {
	// Arrange: the first read of word 1000 is wrong, the second look sees
	// what was written, as when a core misjudges a value.
	e := engine(32 << 20)
	var written atomic.Uint64
	e.afterFill = func(mem []uint64) {
		written.Store(mem[1000])
		mem[1000] ^= 1 << 3
	}
	base := e.load
	e.load = func(p *uint64) uint64 {
		v := base(p)
		if v^written.Load() == 1<<3 {
			return written.Load()
		}
		return v
	}

	// Act
	got, err := e.RunMemory(context.Background(), 50, 1, 0, noReport)

	// Assert
	if err != nil || got.Errors != 0 || got.Transient != len(patterns) {
		t.Fatalf("stored = %d, transient = %d, %v", got.Errors, got.Transient, err)
	}
	if got.First[0].Kind != "transient" {
		t.Fatalf("first = %+v", got.First[0])
	}
}

func TestEngine_RefusesWhenTooLittleIsFree(t *testing.T) {
	// Arrange
	e := engine(8 << 20)

	// Act
	_, err := e.RunMemory(context.Background(), 50, 1, 0, noReport)

	// Assert
	if err == nil {
		t.Fatal("tested with almost no free memory")
	}
}

func TestEngine_StopsWhenCancelled(t *testing.T) {
	// Arrange
	e := engine(64 << 20)
	ctx, cancel := context.WithCancel(context.Background())

	// Act
	got, err := e.RunMemory(ctx, 50, 20, 0, func(float64, string) { cancel() })

	// Assert
	if !errors.Is(err, context.Canceled) || got.Passes != 0 {
		t.Fatalf("passes = %d, err = %v", got.Passes, err)
	}
}

func TestEngine_RejectsOutOfRangeSettings(t *testing.T) {
	// Arrange
	e := engine(64 << 20)

	// Act
	_, low := e.RunMemory(context.Background(), 5, 1, 0, noReport)
	_, many := e.RunMemory(context.Background(), 50, 21, 0, noReport)

	// Assert
	if low == nil || many == nil {
		t.Fatalf("errors = %v, %v", low, many)
	}
}
