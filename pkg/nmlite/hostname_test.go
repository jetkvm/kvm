package nmlite

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestUpdateHostsFileAtomicAndLocalhost(t *testing.T) {
	t.Run("empty file restores localhost entries without leading blank line", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "hosts")
		if err := os.WriteFile(path, nil, 0644); err != nil {
			t.Fatal(err)
		}

		origInfo, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		origIno := origInfo.Sys().(*syscall.Stat_t).Ino

		hm := NewResolvConfManager(nil)
		if err := hm.updateHostsFile(path, "jetkvm-123", "jetkvm-123.local"); err != nil {
			t.Fatalf("updateHostsFile failed: %v", err)
		}

		newInfo, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if newInfo.Sys().(*syscall.Stat_t).Ino == origIno {
			t.Fatalf("expected atomic rename to replace inode, got same inode %d", origIno)
		}
		if mode := newInfo.Mode().Perm(); mode != 0644 {
			t.Fatalf("expected permissions 0644, got %o", mode)
		}

		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 {
			t.Fatalf("expected no leftover temp files, got %d entries", len(entries))
		}

		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want := "127.0.0.1\tlocalhost\n::1\tlocalhost\n127.0.1.1\tjetkvm-123 jetkvm-123.local\n"
		if string(got) != want {
			t.Fatalf("got:\n%q\nwant:\n%q", string(got), want)
		}
	})

	t.Run("missing file is created with localhost and host entries", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "hosts")
		hm := NewResolvConfManager(nil)
		if err := hm.updateHostsFile(path, "jetkvm", "jetkvm.local"); err != nil {
			t.Fatalf("updateHostsFile failed: %v", err)
		}

		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want := "127.0.0.1\tlocalhost\n::1\tlocalhost\n127.0.1.1\tjetkvm jetkvm.local\n"
		if string(got) != want {
			t.Fatalf("got:\n%q\nwant:\n%q", string(got), want)
		}
	})

	t.Run("preserves existing entries and does not duplicate localhost", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "hosts")
		initial := "# custom comment\n127.0.0.1\tlocalhost.localdomain localhost\n::1\tlocalhost ip6-localhost\n127.0.1.1\toldhost oldhost.local\n10.0.0.2\tmybox\n"
		if err := os.WriteFile(path, []byte(initial), 0644); err != nil {
			t.Fatal(err)
		}

		hm := NewResolvConfManager(nil)
		if err := hm.updateHostsFile(path, "newhost", "newhost.example"); err != nil {
			t.Fatalf("updateHostsFile failed: %v", err)
		}

		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want := "# custom comment\n127.0.0.1\tlocalhost.localdomain localhost\n::1\tlocalhost ip6-localhost\n127.0.1.1\tnewhost newhost.example\n10.0.0.2\tmybox\n"
		if string(got) != want {
			t.Fatalf("got:\n%q\nwant:\n%q", string(got), want)
		}
	})

	t.Run("commented localhost is not treated as active entry", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "hosts")
		initial := "# 127.0.0.1 localhost\n127.0.1.1\tjetkvm-abc jetkvm-abc.local"
		if err := os.WriteFile(path, []byte(initial), 0644); err != nil {
			t.Fatal(err)
		}

		hm := NewResolvConfManager(nil)
		if err := hm.updateHostsFile(path, "jetkvm-abc", "jetkvm-abc.local"); err != nil {
			t.Fatalf("updateHostsFile failed: %v", err)
		}

		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		content := string(got)
		if !strings.Contains(content, "127.0.0.1\tlocalhost\n") {
			t.Fatalf("expected IPv4 localhost entry, got:\n%s", content)
		}
		if !strings.Contains(content, "::1\tlocalhost\n") {
			t.Fatalf("expected IPv6 localhost entry, got:\n%s", content)
		}
		if !strings.Contains(content, "# 127.0.0.1 localhost\n") {
			t.Fatalf("expected comment to be preserved, got:\n%s", content)
		}
	})
}
