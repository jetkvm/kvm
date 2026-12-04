#!/usr/bin/env bash
set -euo pipefail

title="Recovery Mode: unknown process issue"
label="need-more-details"
grace_days=7
reminder_marker="<!-- diagnostics-reminder -->"
closed_marker="<!-- diagnostics-closed -->"
attachment_pattern='https://github\.com/(user-attachments|[^/[:space:]]+/[^/[:space:]]+)/files/[0-9]+/'

usage="usage: GH_REPO=<owner>/<name> scripts/diagnostics_reminder.sh [--dry-run] [issue...]"
dry_run=false
if [[ "${1:-}" == "--dry-run" ]]; then
    dry_run=true
    shift
fi
repo="${GH_REPO:?set GH_REPO to <owner>/<name>}"
for issue in "$@"; do
    [[ "$issue" =~ ^[0-9]+$ ]] || { echo "$usage" >&2; exit 2; }
done

read -r -d '' reminder_body <<EOF || true
$reminder_marker
Thanks for the report. To find the cause, we need the diagnostics file from your JetKVM. This issue does not have one yet.

If you clicked **Download Logs & Report Issue**, your browser already saved the file. Look in your Downloads folder for a file with a name like \`jetkvm-diagnostics-20261204-101500.zip\`.

If you cannot find the file, download it again:

1. Open the JetKVM web interface.
2. Go to **Settings > Advanced**.
3. Turn on **Troubleshooting Mode**.
4. Click **Download Diagnostics**.

To attach the file, drag the ZIP file into a comment on this issue, and then click **Comment**.

> [!NOTE]
> Everyone can see this issue. The file contains logs and settings from your device. You can open the ZIP and remove information that you do not want to share before you attach it.

If this issue has no diagnostics file after $grace_days days, we will close it. When you attach the file later, the issue opens again.
EOF

read -r -d '' closed_body <<EOF || true
$closed_marker
We closed this issue because it has no diagnostics file, and we cannot find the cause without one.

If the problem continues, attach the diagnostics ZIP file in a comment. The issue then opens again. The comment above tells you how to get the file.
EOF

act() {
    echo "#$1: $2"
    [[ "$dry_run" == true ]] && return
    shift 2
    "$@"
}

last_closer() {
    gh api "repos/$repo/issues/$1/events" --paginate --jq '.[] | select(.event == "closed") | .actor.login' | tail -n 1
}

list() {
    gh issue list --repo "$repo" --limit 500 --search "in:title \"$title\"" --json number,title "$@" \
        | jq -r --arg title "$title" '.[] | select(.title == $title) | .number'
}

check() {
    local issue=$1 state
    state=$(gh issue view "$issue" --repo "$repo" --json title,state,body,comments,labels | jq -c \
        --arg title "$title" --arg label "$label" --arg pattern "$attachment_pattern" \
        --arg reminder "$reminder_marker" --arg closed "$closed_marker" '
        def bot: .author.login == "github-actions";
        select(.title == $title) | {
            state,
            attached: ([.body, .comments[].body] | any(test($pattern))),
            labeled: (.labels | any(.name == $label)),
            reminded: ([.comments[] | select(bot and (.body | contains($reminder))) | .createdAt | fromdateiso8601] | max),
            closed_before: (.comments | any(bot and (.body | contains($closed))))
        }')
    [[ -n "$state" ]] || return 0

    local open attached labeled reminded closed_before
    open=$(jq -r '.state == "OPEN"' <<<"$state")
    attached=$(jq -r '.attached' <<<"$state")
    labeled=$(jq -r '.labeled' <<<"$state")
    reminded=$(jq -r '.reminded // empty' <<<"$state")
    closed_before=$(jq -r '.closed_before' <<<"$state")

    if [[ "$attached" == true ]]; then
        if [[ "$open" == false && "$closed_before" == true ]]; then
            local closer
            closer=$(last_closer "$issue")
            if [[ "$closer" == "github-actions[bot]" ]]; then
                act "$issue" "reopen, diagnostics attached" gh issue reopen "$issue" --repo "$repo"
                open=true
            fi
        fi
        if [[ "$open" == true && "$labeled" == true && -n "$reminded" ]]; then
            act "$issue" "remove label $label" gh issue edit "$issue" --repo "$repo" --remove-label "$label"
        fi
        return 0
    fi

    [[ "$open" == true ]] || return 0
    if [[ -z "$reminded" ]]; then
        act "$issue" "add label $label" gh issue edit "$issue" --repo "$repo" --add-label "$label"
        act "$issue" "ask for diagnostics" gh issue comment "$issue" --repo "$repo" --body "$reminder_body"
    elif [[ "$closed_before" == false ]] && (($(date +%s) - ${reminded%.*} >= grace_days * 86400)); then
        act "$issue" "close, no diagnostics after $grace_days days" \
            gh issue close "$issue" --repo "$repo" --reason "not planned" --comment "$closed_body"
    fi
}

issues=("$@")
if [[ ${#issues[@]} -eq 0 ]]; then
    found=$(list --state open)
    found+=$'\n'$(list --state closed --label "$label")
    mapfile -t issues < <(grep . <<<"$found" || true)
fi
for issue in "${issues[@]}"; do
    check "$issue"
done
