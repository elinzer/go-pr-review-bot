# go-pr-review-bot

Single-operator macOS automation that briefs you in Slack on each PR requesting your team's review: what the Jira ticket asks for, what the PR does, where the two diverge, and where to look hard. You write every review comment; the bot never writes to GitHub.

## Setup

Requires Go 1.26.

```bash
cp .env.example .env
chmod 600 .env
# fill in .env
go build -o pr-review-bot ./cmd/pr-review-bot
```

The GitHub token needs read access only: fine-grained, scoped to the repos your team reviews, with `pull_requests: read` and `contents: read`.

`SLACK_WEBHOOK_URL` is an incoming webhook for the channel that should receive briefings. It is required unless `DRY_RUN=true`.

## Brief one PR

```bash
./pr-review-bot -pr https://github.com/owner/repo/pull/123
```

Prints the briefing to stdout and its cost to stderr. It reads and writes no state, so it can run repeatedly against any PR, open or closed. Add `-post` to also send it to Slack.

This is the prompt-tuning loop: edit `internal/prompt/briefing_system.md`, rebuild (the prompt is embedded in the binary), and run again.

## Poll once

```bash
DRY_RUN=true ./pr-review-bot
```

A dry run logs briefings instead of posting them, but it still calls the model and marks each PR done in the state file. Set `STATE_PATH` and `EVENTS_PATH` to scratch files to keep those PRs eligible for a real briefing.

## Install as a launchd agent

The agent polls every 15 minutes and once at load.

```bash
mkdir -p ~/Library/Logs/go-pr-review-bot
sed -e "s|__PROJECT_PATH__|$(pwd)|g" -e "s|__HOME__|$HOME|g" \
    com.elinzer.go-pr-review-bot.plist \
    > ~/Library/LaunchAgents/com.elinzer.go-pr-review-bot.plist
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.elinzer.go-pr-review-bot.plist
```

An edited `.env` takes effect at the next poll. A rebuilt binary needs a reload, because launchd pins the binary's code hash when the agent loads and kills any other build with `OS_REASON_CODESIGNING`:

```bash
go build -o pr-review-bot ./cmd/pr-review-bot
launchctl bootout gui/$(id -u)/com.elinzer.go-pr-review-bot
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.elinzer.go-pr-review-bot.plist
```

If the project lives under `~/Documents`, `~/Desktop`, or `~/Downloads`, macOS may ask whether `pr-review-bot` can access that folder. Allow it: until you answer, the run hangs with an empty log. Rebuilding the binary can trigger the prompt again.

## Pause / resume

At login, launchd reloads every plist in `~/Library/LaunchAgents`, so disable the job as well as stopping it.

Pause:

```bash
launchctl bootout gui/$(id -u)/com.elinzer.go-pr-review-bot
launchctl disable gui/$(id -u)/com.elinzer.go-pr-review-bot
```

Resume:

```bash
launchctl enable gui/$(id -u)/com.elinzer.go-pr-review-bot
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.elinzer.go-pr-review-bot.plist
```

To remove it for good, pause it and delete the plist from `~/Library/LaunchAgents`.

## Logs and data

- `~/Library/Logs/go-pr-review-bot/stderr.log`: run logs
- `state.json`: which PRs are done
- `briefings.jsonl`: one event per briefing, skip, failure, and digest

PRs you authored are skipped, based on the account that owns `GITHUB_PAT`; use `-pr` to brief one anyway. A PR is briefed once; new pushes don't trigger another briefing. After three failed attempts the bot gives up on a PR. A PR whose diff alone exceeds the input budget gets a short "too large to brief" notice and no model call.

## Differences from the Python bot

- Posts Slack briefings instead of drafting pending GitHub reviews.
- Read-only on GitHub.
- The weekly Slack digest covers cost and volume only, with no review-outcome tracking or stats CLI.
- `SLACK_WEBHOOK_URL` is required, because Slack is the only output.
- Reads the Python `state.json`, so PRs already reviewed there are not briefed. Never point both bots at the same file.
