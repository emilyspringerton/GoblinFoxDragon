# GFD auto-deploy → play.okemily.com

Every push to `master` (code, not docs) runs `.github/workflows/deploy.yml`:

1. `go test ./apps2/mud/... ./server/...`: if the suites fail, nothing ships.
2. Builds `bin/mud` and `bin/server-go` (static, linux/amd64) and packs them with `data/`, `ops/genesis/` and `REVISION`.
3. Pipes the tarball over SSH to the game box. The key is a **forced command** bound to `gfd-receive.sh`, so it
   can't open a shell.
4. `gfd-receive` backs up the live release to `/srv/games/gfd/.prev/` and installs the new one. It restarts
   `gfd-server-go` + `gfd-mud`, then checks that telnet 2323, web 8480 and worldapi 7070 answer and the units stay
   active. If the check fails, it **rolls back** to `.prev` and the run goes red.

`/srv/games/gfd/var` (characters, player ids, the ssh host key) is never touched. The live commit is in
`/srv/games/gfd/REVISION`.

## Status

2026-11-28: **live.** `gfd-receive` is installed, the `gfd-ci-deploy` key is a forced command in root's `authorized_keys`, and the
`GFD_DEPLOY_SSH_KEY` repo secret is set. CI run 46098948795 (workflow_dispatch) tested, built, shipped `f665ae9` and passed the
health check. Every push to master now deploys. The private key exists only as that secret; the `.pub` is in `~/secrets`.

## One-time setup (already done; redo only if the box or key is lost. Needs root on the game box and admin on the GitHub repo)

```bash
# 1. a deploy key just for this (no passphrase)
ssh-keygen -t ed25519 -N '' -C gfd-ci-deploy -f gfd_deploy

# 2. install the receiver and authorize the key as a forced command
scp GoblinFoxDragon/ops/deploy/gfd-receive.sh root@play.okemily.com:/usr/local/sbin/gfd-receive
ssh root@play.okemily.com "chmod 755 /usr/local/sbin/gfd-receive && \
  echo 'restrict,command=\"/usr/local/sbin/gfd-receive\" $(cat gfd_deploy.pub)' >> /root/.ssh/authorized_keys"

# 3. give GitHub the private key, then throw away the local copy
gh secret set GFD_DEPLOY_SSH_KEY -R emilyspringerton/GoblinFoxDragon < gfd_deploy
shred -u gfd_deploy    # keep gfd_deploy.pub in ~/secrets if you like

# 4. first run
gh workflow run deploy.yml -R emilyspringerton/GoblinFoxDragon && gh run watch -R emilyspringerton/GoblinFoxDragon
```

After you change `gfd-receive.sh`, scp it to the box again (step 2's first line). CI doesn't update the receiver.

## If the box is rebuilt

The workflow pins the box's SSH host key. When the key changes, update `GFD_KNOWN_HOSTS` in the workflow, or set the
repo variable `GFD_DEPLOY_KNOWN_HOSTS` to the output of `ssh-keyscan -t ed25519 play.okemily.com`. Then redo setup
step 2.

## Manual rollback

```bash
ssh root@play.okemily.com 'cd /srv/games/gfd && cat .prev/REVISION && \
  cp -a .prev/bin/. bin/ && rm -rf data && cp -a .prev/data data && systemctl restart gfd-server-go gfd-mud'
```
