package memtest

import (
	"context"
	"errors"
	"testing"
)

func engine(free uint64) *Engine {
	e := New(Deps{Memory: func(context.Context) (uint64, uint64, error) { return 64 << 30, free, nil }})
	e.headroom = 0
	return e
}

func TestEngine_CleanMemoryPassesEveryPattern(t *testing.T) {
	// Arrange
	e := engine(64 << 20)

	// Act
	got, err := e.RunMemory(context.Background(), 50, 2, func(float64, string) {})

	// Assert
	if err != nil || got.Errors != 0 || got.Passes != 2 || got.Bytes != 32<<20 {
		t.Fatalf("result = %+v, %v", got, err)
	}
	if len(got.Patterns) != len(patterns)+1 {
		t.Fatalf("patterns = %+v", got.Patterns)
	}
}

func TestEngine_FindsAFlippedBit(t *testing.T) {
	// Arrange: bit 3 of word 1000 flips after every fill.
	e := engine(32 << 20)
	e.afterFill = func(mem []uint64) { mem[1000] ^= 1 << 3 }

	// Act
	got, err := e.RunMemory(context.Background(), 50, 1, func(float64, string) {})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if got.Errors != len(patterns) { // every pattern sees it; the inverted check reads a word the random check rewrote
		t.Fatalf("errors = %d, want %d: %+v", got.Errors, len(patterns), got.Patterns)
	}
	first := got.First[0]
	if first.Offset != 8000 || first.Bits != "0x0000000000000008" || first.Pass != 1 {
		t.Fatalf("first = %+v", first)
	}
}

func TestEngine_RefusesWhenTooLittleIsFree(t *testing.T) {
	// Arrange
	e := engine(8 << 20)

	// Act
	_, err := e.RunMemory(context.Background(), 50, 1, func(float64, string) {})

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
	got, err := e.RunMemory(ctx, 50, 20, func(float64, string) { cancel() })

	// Assert
	if !errors.Is(err, context.Canceled) || got.Passes != 0 {
		t.Fatalf("passes = %d, err = %v", got.Passes, err)
	}
}

func TestEngine_RejectsOutOfRangeSettings(t *testing.T) {
	// Arrange
	e := engine(64 << 20)

	// Act
	_, low := e.RunMemory(context.Background(), 5, 1, func(float64, string) {})
	_, many := e.RunMemory(context.Background(), 50, 21, func(float64, string) {})

	// Assert
	if low == nil || many == nil {
		t.Fatalf("errors = %v, %v", low, many)
	}
}
