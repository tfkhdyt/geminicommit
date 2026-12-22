package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var benchSink any

func TestParseDiffFileNames(t *testing.T) {
	cases := []struct {
		name string
		diff string
		want []string
	}{
		{
			name: "empty",
			diff: "",
			want: nil,
		},
		{
			name: "two files",
			diff: "diff --git a/main.go b/main.go\nindex 1..2 100644\n" +
				"diff --git a/cmd/root.go b/cmd/root.go\nindex 3..4 100644\n",
			want: []string{"main.go", "cmd/root.go"},
		},
		{
			name: "rename uses the new path",
			diff: "diff --git a/old.go b/new.go\nsimilarity index 90%\n",
			want: []string{"new.go"},
		},
		{
			name: "path with spaces",
			diff: "diff --git a/my file.txt b/my file.txt\n",
			want: []string{"my file.txt"},
		},
		{
			name: "quoted path",
			diff: "diff --git \"a/caf\\303\\251.go\" \"b/caf\\303\\251.go\"\n",
			want: []string{"café.go"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseDiffFileNames(tc.diff)
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("parseDiffFileNames() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLimitDiff(t *testing.T) {
	t.Run("under budget is unchanged", func(t *testing.T) {
		diff := "diff --git a/a.go b/a.go\n+small\n"
		if got := limitDiff(diff, maxDiffChars); got != diff {
			t.Fatalf("limitDiff() changed a small diff: %q", got)
		}
	})

	t.Run("plain text is cut to the budget", func(t *testing.T) {
		diff := strings.Repeat("x", 1000)
		got := limitDiff(diff, 100)
		if len(got) > 100 {
			t.Fatalf("limitDiff() returned %d chars, want at most 100", len(got))
		}
		if !strings.HasSuffix(got, diffTruncationMarker) {
			t.Fatalf("limitDiff() did not add the truncation marker: %q", got)
		}
	})

	t.Run("budget is shared between files", func(t *testing.T) {
		diff := sampleDiff(10)
		got := limitDiff(diff, 2000)
		if len(got) > 2000 {
			t.Fatalf("limitDiff() returned %d chars, want at most 2000", len(got))
		}
		if !strings.Contains(got, "diff --git a/internal/pkg0/file0.go") {
			t.Fatalf("limitDiff() dropped the first file: %q", got)
		}
		if !strings.Contains(got, "diff --git a/internal/pkg9/file9.go") {
			t.Fatalf("limitDiff() dropped the last file")
		}
	})
}

func TestUntrackedFileDiff(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "hello.txt")
	if err := os.WriteFile(file, []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, ok := untrackedFileDiff(file)
	if !ok {
		t.Fatal("untrackedFileDiff() skipped a text file")
	}
	for _, want := range []string{
		"diff --git a/" + file,
		"@@ -0,0 +1,2 @@",
		"+one",
		"+two",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("untrackedFileDiff() = %q, want it to contain %q", got, want)
		}
	}
}

func TestUntrackedFileDiff_skipsBinary(t *testing.T) {
	file := filepath.Join(t.TempDir(), "bin.dat")
	if err := os.WriteFile(file, []byte{0x00, 0x01, 0x02}, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := untrackedFileDiff(file); ok {
		t.Fatal("untrackedFileDiff() did not skip a binary file")
	}
}

func TestUntrackedFileDiff_skipsLargeFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "big.txt")
	content := strings.Repeat("a", maxUntrackedFileSize+1)
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := untrackedFileDiff(file); ok {
		t.Fatal("untrackedFileDiff() did not skip a large file")
	}
}

func BenchmarkParseDiffFileNames(b *testing.B) {
	diff := sampleDiff(100)
	b.ReportAllocs()
	for range b.N {
		benchSink = parseDiffFileNames(diff)
	}
}

func BenchmarkLimitDiff(b *testing.B) {
	diff := sampleDiff(100)
	b.SetBytes(int64(len(diff)))
	b.ReportAllocs()
	for range b.N {
		benchSink = limitDiff(diff, maxDiffChars)
	}
}

func BenchmarkParseGitPorcelain(b *testing.B) {
	var status strings.Builder
	for i := range 1000 {
		fmt.Fprintf(&status, " M internal/pkg%d/file%d.go\n", i%10, i)
	}
	git := NewGitService()
	output := []byte(status.String())

	b.ReportAllocs()
	for range b.N {
		files, fileStatus, err := git.parseGitPorcelain(output)
		if err != nil {
			b.Fatal(err)
		}
		benchSink = files
		benchSink = fileStatus
	}
}

// sampleDiff builds a diff with the given number of files.
func sampleDiff(files int) string {
	var b strings.Builder
	for i := range files {
		name := fmt.Sprintf("internal/pkg%d/file%d.go", i%10, i)
		fmt.Fprintf(&b, "diff --git a/%s b/%s\n", name, name)
		b.WriteString("index 1234567..89abcde 100644\n")
		fmt.Fprintf(&b, "--- a/%s\n", name)
		fmt.Fprintf(&b, "+++ b/%s\n", name)
		b.WriteString("@@ -1,3 +1,3 @@\n")
		for j := range 50 {
			fmt.Fprintf(&b, "+line %d of change in %s\n", j, name)
		}
	}
	return b.String()
}
