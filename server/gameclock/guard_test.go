package gameclock

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// guardedDirs are the game server's sources: the mud binary and every server package it builds on.
var guardedDirs = []string{"../../apps2/mud", "../../server"}

var directRead = regexp.MustCompile(`\btime\.(Now|Since|Until)\b`) // calls and func values (clock: time.Now)

// TestNoUnmarkedWallClockReads fails on any direct time.Now/Since/Until in non-test game-server
// code that is not marked "wallclock:" on the same line. Game time goes through gameclock, so the
// fast-forward training server moves every system together; a missed read runs at the wrong
// speed there (plan priority zero, item 2).
func TestNoUnmarkedWallClockReads(t *testing.T) {
	var bad []string
	for _, dir := range guardedDirs {
		err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 1024*1024), 1024*1024)
			for n := 1; sc.Scan(); n++ {
				line := sc.Text()
				code, comment, _ := strings.Cut(line, "//")
				if !directRead.MatchString(code) {
					continue
				}
				if strings.Contains(comment, "wallclock:") {
					continue
				}
				bad = append(bad, path+":"+itoa(n)+": "+strings.TrimSpace(line))
			}
			return sc.Err()
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(bad) > 0 {
		t.Fatalf("%d direct wall-clock reads; use gameclock.Now/Since/Until, or mark a real wall-clock need with a \"// wallclock: why\" comment:\n%s",
			len(bad), strings.Join(bad, "\n"))
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}
