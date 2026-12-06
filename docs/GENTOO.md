# Rootless Gentoo chroot builds

Anneal can maintain Gentoo build roots and publish binary packages to a LAN
binhost **without running anneald as root**. This matters: the agent has shell,
file-write, web-fetch, MCP, and scheduled-task tools, so an autonomous root
session would make every prompt-injection path a host-root compromise.

The design uses:

- **bubblewrap + user namespaces** — the agent gets uid 0 only inside a
  namespace mapped to the unprivileged anneal user; no host root.
- **overlayfs** — the real chroot is a read-only lower; build changes go to a
  user-owned upper directory under `~/.anneal/gentoo/`.
- **a user-owned writable tree** — either a reflink clone/snapshot of the
  chroot or ACLs granting the anneal user write access. Overlayfs needs to be
  able to copy up lower files, so the lower must be writable by the *mapped*
  user.
- **a shared binpkg directory** — only `.gpkg.tar`/`.tbz2` output is published;
  nothing is merged into the real chroot by default.
- **a validated tool** — package atoms are passed as argv, never through a
  shell; no arbitrary `emerge` options are exposed.

## One-time setup

### Option A — user-owned clone (recommended)

A clone keeps the real chroot untouched. A btrfs snapshot created once by root
is the fastest way to get a writable tree:

```sh
# run once as root
btrfs subvolume snapshot -r /mnt/muslos /mnt/anneal-build/muslos
btrfs property set -ts /mnt/anneal-build/muslos ro false
chown -R anneal:anneal /mnt/anneal-build/muslos
```

If the tree is not a btrfs subvolume, copy it as the unprivileged user:

```sh
cp -a --reflink=auto --no-preserve=ownership /mnt/muslos /mnt/anneal-build/muslos
```

`cp` may skip files the user cannot read (for example `/etc/shadow`). That is
acceptable for a build root; a snapshot preserves everything. Refresh the
clone on your own schedule (delete/recreate the snapshot, then re-chown), or
keep the build root persistent and let the overlay upper cache build
dependencies.

### Option B — ACL mode

If you want the tool to operate directly on the real chroot, grant the anneal
user write access with default ACLs so newly created files stay writable:

```sh
# run once as root; replace "anneal" with the service user
setfacl -R  -m u:anneal:rwX /mnt/muslos
setfacl -R -d -m u:anneal:rwX /mnt/muslos
```

This is broader than a clone: the anneal user (and therefore an agent tool
running as that user) can modify the real tree. The overlay still isolates
each build's temporary changes, but `bash` is intentionally available to the
agent; use job-level permission rules and review recurring prompts.

Do **not** run `anneald` as root as a shortcut. `bwrap` is designed to make the
rootless path work.

### Verify user namespaces

```sh
unshare -Ur sh -c 'id'      # uid=0(root) inside the namespace
bwrap --ro-bind / / true    # exit 0
bwrap --version             # needs --overlay-src (0.13 tested)
```

If these fail, the kernel/container has unprivileged user namespaces disabled.
Fix that policy; do not fall back to running emerge as host root. The tool
binds the clone (or `source` in ACL mode) as the overlay lower with
`--overlay-src`; older bubblewrap without that option cannot run builds.

## Configuration

```json
{
  "gentoo": {
    "enabled": true,
    "timeout_s": 21600,
    "tmpfs_mb": 16384,
    "roots": [
      {
        "name": "muslos",
        "source": "/mnt/muslos",
        "base": "/mnt/anneal-build/muslos",
        "overlay_dir": "/var/lib/anneal/.anneal/gentoo/muslos",
        "pkgdir": "/usr/portage/packages",
        "distdir": "/usr/portage/distfiles",
        "binpkg_dir": "/mnt/binhost/muslos",
        "distfiles_dir": "/mnt/anneal-build/muslos/usr/portage/distfiles",
        "emerge_args": ["--update", "--deep", "--newuse", "--with-bdeps=y"]
      },
      {
        "name": "musloszen2",
        "source": "/mnt/musloszen2",
        "base": "/mnt/anneal-build/musloszen2",
        "overlay_dir": "/var/lib/anneal/.anneal/gentoo/musloszen2",
        "pkgdir": "/usr/portage/packages",
        "distdir": "/usr/portage/distfiles",
        "binpkg_dir": "/mnt/binhost/musloszen2",
        "distfiles_dir": "/mnt/anneal-build/musloszen2/usr/portage/distfiles"
      }
    ]
  }
}
```

| key | meaning |
|-----|---------|
| `source` | real chroot; the overlay lower when `base` is empty (ACL mode) |
| `base` | optional user-owned clone/snapshot used as the overlay lower |
| `overlay_dir` | host directory for `upper/` and `work/` |
| `pkgdir` | path inside the chroot where the binpkg output is bind-mounted |
| `distdir` | path inside the chroot for the shared distfiles cache |
| `binpkg_dir` | host directory served to LAN clients |
| `distfiles_dir` | shared download cache; reuse `base/usr/portage/distfiles` to keep the snapshot's existing downloads |
| `no_network` | unshare the network (distfiles and `sync` need network) |
| `no_autounmask` | disable `--autounmask-continue` on `build` (default false) |
| `features` | Portage FEATURES override (default `-userpriv -usersandbox -userfetch -usersync buildpkg`) |
| `emerge_args` | config-trusted extra emerge flags, e.g. `--update --deep --newuse --with-bdeps=y` |
| `env` | extra environment variables inside the sandbox |

`timeout_s` is per tool invocation. A full `@world` binhost build needs several
hours; the example uses 21600 (6h).

Find the chroot's actual `PKGDIR`/`DISTDIR` with:

```sh
bwrap --ro-bind /mnt/muslos / --proc /proc --dev /dev /bin/sh -c \
  'portageq envvar PKGDIR DISTDIR'
```

## How a build runs

For `gentoo action=build root=muslos packages=["app-misc/hello"]`:

```text
bwrap
  --overlay-src <base, or source in ACL mode>
  --overlay <overlay>/upper <overlay>/work /
  --uid 0 --gid 0
  --proc /proc --dev /dev
  --size 17179869184 --tmpfs /dev/shm
  --bind /mnt/binhost/muslos /usr/portage/packages
  --bind /mnt/anneal-build/muslos/usr/portage/distfiles /usr/portage/distfiles
  --dir /var/log/portage
  --bind <overlay>/logs /var/log/portage
  --unshare-all --unshare-user
  --disable-userns
  --share-net
  --die-with-parent --new-session
  --clearenv
  PATH=/usr/sbin:/usr/bin:/sbin:/bin
  PORTAGE_USERNAME=root PORTAGE_GRPNAME=root
  PORTAGE_TMPDIR=/dev/shm PORTAGE_TMPFS=/dev/shm BUILD_PREFIX=/dev/shm
  PORTAGE_LOGDIR=/var/log/portage
  FEATURES=-userpriv -usersandbox -userfetch -usersync buildpkg
  /usr/bin/emerge --buildpkgonly --oneshot --autounmask-continue=y app-misc/hello
```

`--buildpkgonly` builds and packages the requested package but does not merge
it into the build root. Any missing build dependencies are installed into the
overlay (or cached in the persistent upper) and do not touch the real chroot.
`PORTAGE_USERNAME=root` avoids the unmapped portage uid inside the user
namespace. `/dev/shm` is a bounded tmpfs; `make.conf` settings such as
`MAKEOPTS` still apply.

After a sync, Portage may print “An update to portage is available”. Run
`bootstrap` before `build @world`: it merges the latest `sys-apps/portage`
into the overlay (not the real chroot), so the world build runs with the new
Portage. The action is a no-op when Portage is already current.

For binhosts the recommended `emerge_args` are `--update --deep --newuse
--with-bdeps=y`; `--with-bdeps=y` keeps build-time dependencies in the graph,
which matters when only binary packages are published. Interactive flags such
as `-a`/`--ask` and `-v` are not used in unattended runs.

`build` passes `--autounmask-continue=y` so unattended world updates can add
the required keyword/USE/license settings to the overlay's `/etc/portage` and
continue. It is deliberately confined to the overlay; the real chroot is not
modified. Set `no_autounmask: true` on the root to opt out.

Portage's build logs are redirected to `<overlay_dir>/logs` (bind-mounted at
`/var/log/portage`), so they survive the sandbox. On failure the tool appends
the log path and the last 120 lines to its result; that is what the scheduled
job uses to diagnose mismatches instead of guessing from emerge's summary.

The tool actions are:

| action | behavior |
|--------|----------|
| `list` | configured roots |
| `preflight` | check bwrap, source/base, overlay, binpkg, distfile and log paths |
| `info` | `emerge --info` inside the sandbox |
| `sync` | `emaint sync --auto` inside the sandbox (network required); the eix post-sync hook is skipped because it drops privileges with `setgroups` |
| `bootstrap` | `emerge --oneshot sys-apps/portage` — merges the latest Portage into the overlay |
| `pretend` | `emerge --pretend --buildpkgonly <atoms>` |
| `build` | `emerge --buildpkgonly --oneshot --autounmask-continue=y <atoms>` |

Atoms are validated (`app-misc/hello`, `=sys-devel/gcc-15.2.0`,
`app-misc/hello[doc]`, `@world`, `@system`); options and shell metacharacters
are rejected. Every invocation is appended to `~/.anneal/gentoo/audit.jsonl`.

## Binhost

Serve `binpkg_dir` over HTTP from the build box (or the router, via a bind
mount):

```caddyfile
binhost.example.net {
    root * /mnt/binhost
    file_server browse
}
```

On the LAN clients:

```sh
PORTAGE_BINHOST="https://binhost.example.net/muslos"
FEATURES="getbinpkg"
emerge -uDN @world
```

Portage writes the `Packages` index when `buildpkg` runs. If you ever need to
rebuild it manually, run `emaint binhost --fix` inside the same sandbox.

## Scheduled binhost job

After the first manual `sync`, `pretend`, and `build` succeed, create a
recurring job that syncs and rebuilds the world:

```json
{
  "id": "gentoo-binhost",
  "name": "Daily Gentoo binhost",
  "schedule": "0 3 * * *",
  "timezone": "Europe/Amsterdam",
  "prompt": "Use the gentoo tool to sync root muslos (action=sync). If sync fails, report the error and stop; do not build from a stale repo. Then run action=bootstrap to merge the latest sys-apps/portage into the overlay, then build @world with action=build. The build applies autounmask-continue and returns the tail of the Portage build log on failure. If it fails, diagnose from that log: retry action=build once for dependency, keyword, USE or fetch problems; for compile errors report the failing package, phase and key error lines without editing ebuilds. Summarize new .gpkg.tar/.tbz2 files and any failures. Reply with [SILENT] only if nothing was synced or built and there were no errors.",
  "permission_mode": "dontAsk",
  "permission": {"gentoo": "allow"},
  "deliver": ["ntfy"],
  "timeout_s": 21600
}
```

```sh
annealctl schedule add -id gentoo-binhost -name "Daily Gentoo binhost" \
  -schedule "0 3 * * *" -timezone Europe/Amsterdam \
  -permission-mode dontAsk -allow gentoo -deliver ntfy -timeout 21600 \
  -prompt "Use the gentoo tool to sync root muslos, update sys-apps/portage with action=bootstrap, then build @world with action=build. Autounmask-continue is enabled and failed builds return the build-log tail; retry once for dependency/keyword/USE/fetch problems, report compile errors without editing ebuilds, and summarize new packages."
```

The job runs unattended. `dontAsk` means the model cannot invent a shell
command; the only write path is the validated `gentoo` tool. Allow `bash`
explicitly only for specific, reviewed commands.

The sync uses the chroot's `repos.conf`. If `emaint sync --auto` reports
`Unknown module 'gentoo-portage'`, the configured rsync mirror is stale or no
longer serves rsync; set `sync-type = webrsync` (or `git`) with a working
`sync-uri` in the chroot's `repos.conf` and run the job again.

## Security model

- Host root is never required by the agent. `bwrap` creates a user namespace;
  uid 0 inside maps to the unprivileged outside user.
- The real chroot is readable, not writable, in clone mode. In ACL mode the
  service user can write it; that is the trade-off for avoiding a clone.
- Only the overlay, the binpkg output, the distfiles cache, the build-log
  directory, and `/dev`, `/proc`, `/dev/shm` are visible. `$HOME`, the repo,
  SSH keys, and the Docker socket are not bind-mounted. `sync` updates the
  repo inside the persistent overlay upper; `build` autounmask changes land in
  the same overlay's `/etc/portage`, never in the real chroot.
- Ebuilds run as pseudo-root inside the namespace. They can write the overlay
  and network-fetch, but cannot chown host files or load host kernel modules.
  For untrusted or unattended jobs, pre-fetch distfiles and set
  `no_network: true`.
- No shell is involved; package atoms and options are argv elements.
- `--die-with-parent`, `--disable-userns` (paired explicitly with
  `--unshare-user`; bubblewrap does not infer it from `--unshare-all`), and a
  timeout prevent orphan or nested-namespace builds.
- The audit log records action/root/packages/status/duration, new packages,
  and the build-log path on failure.

If a build genuinely needs host privileges (for example mounting a loop
device), run that one operation as a separate, fixed root helper with an
allowlist. Do not give the agent a root shell.
