# Installing this fork

This fork (`feat/engagement-scoped-ui`) adds the engagement picker, finding resolution
(remediated / accepted risk), a browser User-Agent for target traffic, subfinder/dnsx in the
image, and the container helpers in [`tooling/`](tooling/README.md). Claude Code runs on
Windows; artex and its tools run in Docker (Docker Desktop with WSL 2).

## Install (WSL, Ubuntu)

```sh
# 1. Get the code
mkdir -p ~/docker && cd ~/docker
git clone -b feat/engagement-scoped-ui https://github.com/hitem/ARTEX-CC.git
cd ARTEX-CC
git remote add upstream https://github.com/SREsAreHumanToo/ARTEX-CC.git

# 2. Pin the MCP token, so restarts and rebuilds never break Claude's connection
echo "ARTEX_MCP_TOKEN=$(openssl rand -hex 32)" > .env && chmod 600 .env

# 3. Build and start
docker compose up -d --build

# 4. Setup token for the first web login
docker compose logs artex | grep "Setup token"     # or: docker exec artex-cc-artex-1 artex-cc web-info
```

5. In your Windows browser, open http://localhost:9400, paste the setup token, and choose a password.

6. Initialize the container tooling (nuclei templates, wordlists, browser User-Agent,
   recording-proxy CA trust, `egress`). Still in `~/docker/ARTEX-CC`:

   ```sh
   cp tooling/egress.local.example tooling/egress.local   # optional: only if you run egress exits (step 8)
   docker cp tooling/egress.sh artex-cc-artex-1:/tmp/egress.sh
   [ -f tooling/egress.local ] && docker cp tooling/egress.local artex-cc-artex-1:/tmp/egress.local
   docker exec -i artex-cc-artex-1 sh -s < tooling/container-init.sh
   ```

   Rerun this after every container rebuild. `tooling/update_artex.sh` does it for you.

7. Connect Claude Code (Windows terminal):

   ```powershell
   wsl.exe -- bash -c "grep ARTEX_MCP_TOKEN ~/docker/ARTEX-CC/.env"     # copy the value
   claude mcp add --transport http --scope user artex http://localhost:9400/mcp --header "Authorization: Bearer <token>"
   ```

   Then run `/mcp` in Claude Code and confirm artex shows as connected.

8. Optional: egress exits (VPN proxies for target traffic). See
   [`tooling/egress/docker-compose.example.yml`](tooling/egress/docker-compose.example.yml):
   copy `tooling/egress/.env.example` to `tooling/egress/.env`, add your WireGuard key, run
   `docker compose up -d` in `tooling/egress`, adjust `tooling/egress.local`, and rerun step 6.

## Updating

```sh
cd ~/docker/ARTEX-CC && bash tooling/update_artex.sh        # PUSH=1 to also push the rebased branch
```

This fast-forwards `main` from upstream, rebases this branch onto it, runs the Go and UI tests,
rebuilds, and reruns the step 6 init. If the rebase stops on a conflict, resolve it (or ask
Claude) and run `git rebase --continue`. Back up the database before a rebuild that adds
migrations:

```sh
docker exec artex-cc-postgres-1 pg_dump -U ccartex -d ccartex -Fc > artex-$(date +%F).dump
```

## Not in the repo (keep or recreate per machine)

| What | Where |
|---|---|
| MCP token | `.env` (step 2) |
| Web UI password, proxy credentials, CA | `/app/data` volume (`auth.json`, `proxy-auth`, `traffic/_ca/`) |
| Engagement data | Postgres volume; move it with `pg_dump` / `pg_restore` |
| Egress exits, proxy credentials | `tooling/egress.local`, `tooling/egress/.env` |
| Claude Code MCP registration | `~/.claude.json` (step 7) |
