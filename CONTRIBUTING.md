# Contributing

Contributions are welcome: bug reports, ideas, documentation and code, and a first pull request
as much as a tenth.

- **A bug or an idea:** open an issue. Rough is fine; for a bug, say what you did, what happened
  and the version (Settings › About).
- **A small fix** (a typo, a clear bug): send the pull request, no issue needed.
- **Something bigger:** open an issue first, so nobody writes something that can't be taken.
- **A security problem:** report it privately ([SECURITY.md](SECURITY.md)).

## Getting it running

You need Go 1.27 or later (`go.mod` names the exact toolchain) and nothing else. The app builds and
its tests run on Windows and Linux.

```bash
go run ./cmd/modelgrimoire -no-gui -dev   # the app: prints the address to open, in a terminal
go test -short ./...                      # the quick tests
go test ./...                             # everything; the UI's tests need Chrome or Edge
CGO_ENABLED=0 GOOS=windows go build -trimpath -ldflags "-s -w -H windowsgui" -o ModelGrimoire.exe ./cmd/modelgrimoire
```

The UI is plain HTML, CSS and JavaScript in `web/static`. With `-dev` it is served from the disk, so
a reload shows a change. Set `CHROME_BIN` if the UI's tests don't find a browser.

You don't have to read all the docs. [docs/README.md](docs/README.md) says which one covers what,
and [docs/conventions.md](docs/conventions.md) how the code is written.

## Pull requests

1. Fork the repository and make a branch.
2. Make the change, with a test where a bug would cost someone their files or their safety.
3. Run `go test -short ./...`, which takes about a minute. CI runs the rest.
4. Open the pull request against `main`, and tick the agreement's line in its description
   (below).

CI doesn't run on a draft: mark the pull request ready when you want it to. GitHub may hold a
newcomer's first runs until the maintainer approves them, so a check that waits isn't something
you did wrong.

It is squash-merged, so your commits can be as untidy as you like; only the pull request's title
is kept to a form, `type(scope): subject`, and the maintainer can fix that. If a step here is
unclear or a check fails and you can't see why, send it anyway and say so.

## The contributor licence agreement

[CLA.md](CLA.md) is one page. You keep your copyright, and you say the contribution is yours to
give. You let the project use it under the GPL and under other licences too, which keeps a paid
edition possible one day. In return, your contribution always stays available under the GPL. To
sign it, tick this line in your pull request's description, where the template has put it:

```
- [x] I have read CLA.md and agree to it.
```

There is no account to make and nothing to send. The "CLA signed" check looks for the ticked line
in each pull request, as no list of who signed is kept; ticking it later runs the check again.

## The name

The licence covers the code, not the name "Model Grimoire" or its logo (NOTICE). A fork made to
send a pull request can stay as it is. A version you publish as an app of your own is welcome
too, under a different name and logo.
