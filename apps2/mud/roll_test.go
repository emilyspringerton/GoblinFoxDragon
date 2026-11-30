package main

import (
	"strings"
	"testing"
	"time"
)

// roll_test.go: founder 2026-11-30 -- "/roll, /random, roll and random all do a 1–100 roll. The server rolls it, and a Fibonacci backoff
// slows down anyone spamming it."

func TestRoll_FibonacciWaits(t *testing.T) {
	want := []int{0, 1, 1, 2, 3, 5, 8, 13, 21, 34, 55, 60, 60}
	for k, w := range want {
		if got := rollWait(k); got != time.Duration(w)*time.Second {
			t.Errorf("rollWait(%d) = %v, want %ds", k, got, w)
		}
	}
}

func TestRoll_EveryNameRollsAndTheZoneHearsIt(t *testing.T) {
	old := rollDie
	rollDie = func() int { return 57 }
	t.Cleanup(func() { rollDie = old })
	for _, cmd := range []string{"roll", "random", "/roll", "/random"} {
		p, out, _ := svWorld(t)
		handle(p, cmd)
		p.w.Flush()
		if !strings.Contains(out.String(), "[Roll] Hero rolls 57 (1-100).") {
			t.Fatalf("%s: %q", cmd, out.String())
		}
	}
}

func TestRoll_SpammingIsSlowedDown(t *testing.T) {
	p, out, _ := svWorld(t)
	t0 := time.Now()
	rolls := func() int { p.w.Flush(); return strings.Count(out.String(), "[Roll]") }
	cmdRoll(p, t0) // free
	cmdRoll(p, t0.Add(500*time.Millisecond))
	if rolls() != 1 || !strings.Contains(out.String(), "rolling too fast") {
		t.Fatalf("the second roll within 1 s must be refused: %q", out.String())
	}
	cmdRoll(p, t0.Add(1*time.Second)) // waited fib(1)=1
	cmdRoll(p, t0.Add(2*time.Second)) // fib(2)=1
	cmdRoll(p, t0.Add(3*time.Second)) // fib(3)=2: too soon
	cmdRoll(p, t0.Add(4*time.Second)) // ok
	cmdRoll(p, t0.Add(6*time.Second)) // fib(4)=3: too soon
	cmdRoll(p, t0.Add(7*time.Second)) // ok
	if got := rolls(); got != 5 {
		t.Fatalf("rolls = %d, want 5", got)
	}
	cmdRoll(p, t0.Add(7*time.Second+rollStreakReset)) // a quiet spell ends the streak
	cmdRoll(p, t0.Add(8*time.Second+rollStreakReset+time.Millisecond))
	if got := rolls(); got != 7 {
		t.Fatalf("after a quiet spell the backoff starts again: rolls = %d, want 7", got)
	}
}
