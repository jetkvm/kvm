package scripts

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const notifyRepo = "owner/kvm"

const ghStandIn = `#!/usr/bin/env bash
set -euo pipefail
if [[ "$1 $2" == "api --paginate" ]]; then
    [[ "$3" == "repos/$GH_REPO/issues/"*/comments ]] || { echo "unexpected gh $*" >&2; exit 1; }
    exit 0
fi
[[ "$4" == "--repo" && "$5" == "$GH_REPO" ]] || { echo "unexpected gh $*" >&2; exit 1; }
case "$1 $2" in
"release view")
    [[ "$6 $7 $8" == "--json isDraft,url --jq" ]] || { echo "unexpected gh $*" >&2; exit 1; }
    case "$GH_RELEASE" in
    missing) echo "release not found" >&2; exit 1 ;;
    draft) draft=true ;;
    *) draft=false ;;
    esac
    jq -r "$9" <<<"{\"isDraft\":$draft,\"url\":\"https://github.example/$5/releases/$3\"}"
    ;;
"pr view")
    case "$3" in
    11) issue=5 ;;
    12) issue=6 ;;
    *) echo "GraphQL: Could not resolve to a PullRequest with the number of $3." >&2; exit 1 ;;
    esac
    echo "{\"closingIssuesReferences\":[{\"number\":$issue,\"repository\":{\"name\":\"kvm\",\"owner\":{\"login\":\"owner\"}}}]}"
    ;;
"issue comment")
    [[ "$6" == "--body" ]] || { echo "unexpected gh $*" >&2; exit 1; }
    printf '%s' "$7" >"$GH_COMMENTS/$3"
    ;;
*)
    echo "unexpected gh $*" >&2
    exit 1
    ;;
esac
`

type notifyCheckout struct {
	dir      string
	script   string
	comments string
	env      []string
}

func newNotifyCheckout(t *testing.T) *notifyCheckout {
	t.Helper()
	source, err := os.ReadFile("release_notify.sh")
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("release_notify.sh is not beside the test binary")
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"bash", "git", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
	root := t.TempDir()
	c := &notifyCheckout{
		dir:      filepath.Join(root, "repo"),
		script:   filepath.Join(root, "release_notify.sh"),
		comments: filepath.Join(root, "comments"),
	}
	bin := filepath.Join(root, "bin")
	for _, dir := range []string{c.dir, c.comments, bin} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(ghStandIn), 0o755); err != nil {
		t.Fatal(err)
	}
	c.env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GH_REPO="+notifyRepo,
		"GH_COMMENTS="+c.comments,
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_SYSTEM="+os.DevNull,
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	)

	c.git(t, "init", "-q", "-b", "dev")
	c.commit(t, "Initial", "release/1.0.0")
	baseline := strings.TrimSpace(c.git(t, "rev-parse", "HEAD"))
	c.commit(t, "Fix A (#11)", "release/1.0.1-dev202611010000")
	c.commit(t, "Fix B (#12)", "release/1.0.1")

	baselineLine := regexp.MustCompile(`(?m)^baseline=[0-9a-f]{40}$`)
	if n := len(baselineLine.FindAll(source, -1)); n != 1 {
		t.Fatalf("release_notify.sh has %d baseline lines, want 1", n)
	}
	source = baselineLine.ReplaceAll(source, []byte("baseline="+baseline))
	if err := os.WriteFile(c.script, source, 0o755); err != nil {
		t.Fatal(err)
	}
	return c
}

func (c *notifyCheckout) git(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = c.dir
	cmd.Env = c.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (c *notifyCheckout) commit(t *testing.T, subject, tag string) {
	t.Helper()
	c.git(t, "commit", "-q", "--allow-empty", "-m", subject)
	c.git(t, "tag", tag)
}

func (c *notifyCheckout) notify(t *testing.T, release, version string) (string, error) {
	t.Helper()
	cmd := exec.Command("bash", c.script, version)
	cmd.Dir = c.dir
	cmd.Env = append(c.env, "GH_RELEASE="+release)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (c *notifyCheckout) posted(t *testing.T) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(c.comments)
	if err != nil {
		t.Fatal(err)
	}
	posted := map[string]string{}
	for _, entry := range entries {
		body, err := os.ReadFile(filepath.Join(c.comments, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		posted[entry.Name()] = string(body)
	}
	return posted
}

func TestReleaseNotifyLinksThePublishedGitHubRelease(t *testing.T) {
	for _, tc := range []struct {
		version, issue, link string
	}{
		{"1.0.1-dev202611010000", "5", "is in dev release [`1.0.1-dev202611010000`](https://github.example/owner/kvm/releases/release/1.0.1-dev202611010000)"},
		{"1.0.1", "6", "is in release [`1.0.1`](https://github.example/owner/kvm/releases/release/1.0.1)"},
	} {
		t.Run(tc.version, func(t *testing.T) {
			c := newNotifyCheckout(t)
			out, err := c.notify(t, "published", tc.version)
			if err != nil {
				t.Fatalf("release_notify.sh %s: %v\n%s", tc.version, err, out)
			}
			body, ok := c.posted(t)[tc.issue]
			if !ok {
				t.Fatalf("no comment on #%s; output:\n%s", tc.issue, out)
			}
			if !strings.Contains(body, tc.link) {
				t.Errorf("comment on #%s does not link the GitHub release:\n%s", tc.issue, body)
			}
		})
	}
}

func TestReleaseNotifyPostsNothingWithoutAPublishedGitHubRelease(t *testing.T) {
	for _, tc := range []struct {
		release, message string
	}{
		{"draft", "the GitHub release of release/1.0.1 is a draft"},
		{"missing", "could not read the GitHub release of release/1.0.1"},
	} {
		t.Run(tc.release, func(t *testing.T) {
			c := newNotifyCheckout(t)
			out, err := c.notify(t, tc.release, "1.0.1")
			if err == nil {
				t.Errorf("release_notify.sh succeeded for a %s release:\n%s", tc.release, out)
			}
			if !strings.Contains(out, tc.message) {
				t.Errorf("output does not say %q:\n%s", tc.message, out)
			}
			if posted := c.posted(t); len(posted) != 0 {
				t.Errorf("comments posted for a %s release: %v", tc.release, posted)
			}
		})
	}
}
