# Run boxes: one disposable sandbox per test run

Fork addition. A run box is a fresh container for one test run, deleted when the run ends.
It has the same tools and proxy setup as the shared runner (`artex-cc-runner-1`), its own
firewall (a netguard container with the same rules) and a writable filesystem, so the agent can
install tools it needs with `install-tool`. Nothing carries over from one run to the next.

```sh
R=tooling/run/run.sh
bash $R build                                   # once, and after artex-cc:local is rebuilt
ID=$(bash $R start example-com "example.com")   # label, engagement
bash $R exec "$ID" nuclei -u https://example.com -as -rl 5 -c 5 -no-mhe
bash $R install "$ID" github projectdiscovery/httpx --reason "probe the discovered web hosts"
bash $R installs "$ID"                          # what was installed or refused
bash $R stop "$ID" <workspace>/example.com/<YYYY-MM-DD>/raw   # collect, then delete
```

`stop` writes `run-<id>/` with `work/` (everything the run left in `/work`), `installs.jsonl`,
`installed-tools.txt` (for the report) and `run-info.txt` (times, image, files with checksums).

## What is the same as the shared runner

- Commands run as an unprivileged user (10002) with `no-new-privileges`; it cannot write system
  folders or `/opt/tools`.
- Every proxy-aware tool goes through the artex recording proxy (Traffic page, scope guard,
  private-destination guard); the exit is still chosen with `egress pick` in the artex container.
- The firewall refuses loopback, private, link-local, CGNAT and reserved ranges and IPv6, and
  allows only the recording proxy port on the compose network.
- No artex data, database or tokens; tool data (templates, wordlists) read-only.

## install-tool

Runs as root inside the box, started only from the host (`run.sh install`), so tools that face a
target can never become root themselves. Sources: Alpine packages, PyPI (wheels only, no build
code), npm (install scripts off), the Go module proxy, and GitHub releases of the named project
(checksum-verified when the project publishes checksums). It refuses URLs, paths, tunnels and
anonymizers that would carry traffic around the recording proxy, container tools, and names that
look like a well-known tool but are not it (`--confirm-name` after checking). Every attempt is
logged with its reason. Downloads go through the recording proxy, so the package hosts must be in
`/app/data/tooling/scope-allow.txt` (added by `tooling-init`; on older installs the operator adds
them).
