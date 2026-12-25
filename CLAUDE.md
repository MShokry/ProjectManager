# ProjectManager (`pm`)

Local assistant for project managers: Go program with an embedded dashboard; the agent is the user's own `claude` CLI. Read `docs/HANDOFF.md` first, then only what the task needs.

- Go is not on PATH: `export PATH="$HOME/sdk/go1.27.5/bin:$PATH" CGO_ENABLED=0`. `go.mod` changes need the owner's OK.
- Check before saying done: `gofmt -l .`, `go vet ./...`, `GOOS=windows GOARCH=amd64 go vet ./...`, `go test ./...`.
- The owner uses the app with real data. Tests and trials always set `PM_HOME` to a temporary folder. Never copy over a running program; build into `dist/new/`.
- Any change to the database needs a new schema number and a migration tested on every old schema (`internal/store/migrate*_test.go`).
- A wrong amount, date or unit is never accepted silently. Answers come only from documents and records, with sources.
- Real `claude` calls use the owner's plan: few, short, invented documents only.
- Commit only when the owner asks. Talk to the owner in short, plain Egyptian Arabic.
