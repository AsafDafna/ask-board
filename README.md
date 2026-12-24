# ask-board

ask-board is for people who run agent sessions in T3 Code on a Mac.
The sessions (Claude, Codex, Gemini, Grok) ask you questions on one web page and keep working while they wait.
You answer in T3's side panel or on your iPhone, and the answer goes back to the session that asked.

## What it does

- A question can have options to pick from, a picture, or a draft, such as an email that you check before it goes out.
- You can answer a question, put it off with Later, or close it. The session gets a message each time.
- The Mac and the iPhone can show an alert when a session asks something new.

## Needs

- A Mac with T3 Code.
- Tailscale, signed in on the Mac. The iPhone needs the Tailscale app, signed in to the same account: the page refuses any other Tailscale login.
- MagicDNS and HTTPS certificates, turned on in Tailscale. Both are on the DNS page of its admin console.
- Go 1.27 or later.
- Apple's command-line tools with Swift 6, for the helper app:

  ```
  xcode-select --install
  ```
- Port 8721 free on the Mac. Setup also uses port 8445 in Tailscale, and replaces a Tailscale rule that is already on it.

## Install

1. Clone this repo.
2. In T3, ask any session the following, with your clone's folder in place of `<repo folder>`:

   ```
   Set up ask-board from <repo folder>: run its setup, add the T3 tool setting it prints, open the page it prints in your side panel, and ask me before you add the Codex line.
   ```

   The session runs setup in the repo folder. Setup takes no arguments:

   ```
   go run ./cmd/ask-board setup
   ```

   Setup builds the `ask-board` command into `~/.local/bin` and the helper app into `~/Applications/Ask Board.app`, and starts both with launch agents.
   It serves the page on your tailnet at `https://<your-mac>.<your-tailnet>.ts.net:8445/`.
   It prints the page address, the T3 tool setting, and one line for Codex's rules file, `~/.codex/AGENTS.md`.
   The session adds the tool setting with T3's own tool, because only a T3 session can add one.
   Codex needs its line to ask on the page by itself. If you do not use Codex, say no to it.
3. When macOS asks, allow notifications for Ask Board. If you missed the prompt, turn them on in System Settings > Notifications > Ask Board.
4. Copy the key to the clipboard. Run this in Terminal on the Mac; it never prints the key.

   ```
   ~/.local/bin/ask-board key
   ```

5. Paste the key into the page in T3's side panel.
6. Start a new session. Sessions that were already open do not get the tool.

In a live chat, a session still asks in the chat. It uses the page while background work runs, when you gave it a task and left, or to show you a draft.

## iPhone

1. Open the page address in Safari.
2. Tap Share, then Add to Home Screen.
3. Open the new icon. It keeps its own key, separate from Safari.
4. Run `~/.local/bin/ask-board key` in Terminal on the Mac again, and paste the key on the iPhone. The shared clipboard carries it over. It needs the same Apple Account and Handoff turned on, on both devices.
5. Tap **Turn on alerts**.

## Alerts

The Mac alerts whether or not you are at the Mac. A click on the alert opens the session that asked.
The iPhone alerts only when the Mac has had no keyboard or mouse input for 3 minutes.

Both alert for a new question when no other question from that session waits for you, and for an agent's reply when you wrote last on that question. After 3 questions in 10 minutes that you wrote nothing on, that session's next questions do not alert until it asks less often. The page still shows them, and they do not hold back later alerts.

## What it protects

Agents and the Mac alerts reach the server through a file that only your account can open.
The page needs both your Tailscale login and the key.

Know these limits before you install it:

- Any program that runs as you can read the key, and with the key it can answer your agents' questions.
- ask-board is meant for a Mac that only you use. After the server crashes, or while you are logged out, another account or a sandboxed app can take the page's local port, and your next visit, or a page that is still open, gives it the key. An app that runs under an administrator account can also redirect the page in Tailscale itself.
- The page's cookie holds the key, and your browser sends it to every Tailscale page on the same Mac name, whatever the port. Serve only pages that you trust there.

To replace the key, run this in the repo folder, then paste the new key into the page on each device:

```
rm ~/Library/Application\ Support/ask-board/key
go run ./cmd/ask-board setup
~/.local/bin/ask-board key
```

## Update

Pull the repo and run setup again in the repo folder:

```
git pull
go run ./cmd/ask-board setup
```

Setup updates the app in place. It keeps the key, the iPhone alerts and the questions. An open page loads its new version by itself, after you send what you typed. Sessions that are already open may keep the old tools until they restart; new sessions get the update.

## Uninstall

```
tailscale serve --https=8445 off
launchctl bootout gui/$(id -u)/local.ask-board.alerts
launchctl bootout gui/$(id -u)/local.ask-board
rm ~/Library/LaunchAgents/local.ask-board.alerts.plist ~/Library/LaunchAgents/local.ask-board.plist
rm -r ~/Applications/Ask\ Board.app
rm ~/.local/bin/ask-board
```

If `tailscale` is not on your PATH, use the path in `tailscalePath` in `~/Library/Application Support/ask-board/settings.json`.

Then ask a T3 session to remove the T3 tool setting named `ask-board`. If you added the Codex line, delete it from `~/.codex/AGENTS.md`.

These commands keep your questions, the key and the settings. To delete them too, with the log:

```
rm -r ~/Library/Application\ Support/ask-board
rm ~/Library/Logs/ask-board.log
```

## Licence

MIT. The text is in [LICENSE](LICENSE).
