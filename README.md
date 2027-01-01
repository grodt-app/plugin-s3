# plugin-s3

Stores Grodt's backups in any S3-compatible bucket: Cloudflare R2, Amazon S3, Backblaze B2, Hetzner, Wasabi, MinIO
and others. It is the backup destination named "S3-compatible storage" on Grodt's Backups screen. Grodt sends only
encrypted backups to it, so an admin must set a backup passphrase before turning it on.

## Install

1. Download `s3-vX.Y.Z.tar.gz` from the repository's release.
2. Unpack it into Grodt's plugin folder (`/plugins` in the container, `PLUGINS_DIR` otherwise):
   `tar -C /path/to/plugins -xzf s3-vX.Y.Z.tar.gz`. This gives `plugins/s3/manifest.json` and
   `plugins/s3/bin/<os>-<arch>`.
3. Within a few seconds the plugin shows on the Plugins page, where it is enabled.

To update, replace the folder with the new release's. To remove, delete the folder.

## Setup

| Setting | Required | What it is |
| --- | --- | --- |
| Bucket URL | yes | The bucket's S3 API address, `https://<host>/<bucket>`. A path after the bucket is a folder in it (`https://<host>/<bucket>/grodt/`). Amazon's own form `https://<bucket>.s3.<region>.amazonaws.com` works too. |
| Access key ID | yes | A key limited to this one bucket, with read and write. |
| Secret access key | yes | The secret of that key. |
| Region | no | Leave empty for R2, Amazon, Backblaze, Hetzner and Wasabi (worked out from the address; `auto` for R2). Set it for others that need one. |

Turn the destination on on the Backups screen and press **Test**. It stores, lists, reads back and deletes a small
file and says which step failed. If Test passes, backups work.

## Several locations

Grodt may keep several backups of this destination, each an S3 location with its own connection: two providers, or
two buckets. An admin adds them on the Backups screen, and each location has its own Bucket URL, access key and
region; its backups go only there, never to another location's bucket.

The settings on the Plugins page are the fallback for an older Grodt, or for a location made before version 0.4.0:
a call that carries its location's values never reads them.

## Providers

### Cloudflare R2

Bucket URL `https://<account id>.r2.cloudflarestorage.com/<bucket>` (a bucket in the EU jurisdiction:
`https://<account id>.eu.r2.cloudflarestorage.com/<bucket>`; FedRAMP: `.fedramp.`). Keys: an R2 API token with the
permission "Object Read & Write", applied to this bucket only; Cloudflare shows its Access Key ID and Secret Access
Key once, when it is created. Region: leave empty (`auto`).

### Amazon S3

`https://s3.<region>.amazonaws.com/<bucket>` or `https://<bucket>.s3.<region>.amazonaws.com`. Keys: an IAM user's
access key, whose policy allows `s3:PutObject`, `s3:GetObject`, `s3:DeleteObject` on `arn:aws:s3:::<bucket>/*` and
`s3:ListBucket` on `arn:aws:s3:::<bucket>`. Region: empty.

### Backblaze B2

`https://s3.<region>.backblazeb2.com/<bucket>`, with the S3 endpoint shown on the bucket's page. Keys: an application
key restricted to the bucket (its keyID and applicationKey). Region: empty.

### Hetzner Object Storage

`https://<location>.your-objectstorage.com/<bucket>`, such as `fsn1`. Region: leave empty (the location, such as `fsn1`, is worked out from the address).

### Wasabi

`https://s3.<region>.wasabisys.com/<bucket>`. Region: leave empty (worked out from the address).

### MinIO (self-hosted)

`http://<host>:9000/<bucket>` (or `https://` behind TLS). Region: empty unless the server sets one.

### Other providers

Use the bucket's S3 endpoint and press Test.

## Restoring a backup

Grodt restores from a file on its server (`grodt restore`, in Grodt's run guide, `docs/running.md`). Download the
backup from the bucket first, with the provider's dashboard or a tool such as `rclone`, then restore it. The plugin
does not delete anything but Grodt's own backups (`grodt-backup-…`), beyond each destination's keep count.

## How it works

- Path-style requests.
- One upload per backup (files up to 5 GiB).
- No checksum headers sent unless the provider requires them (Cloudflare R2 refuses the ones newer S3 clients send
  by default).
- One request token from Grodt's limit (60 a minute, 1,000 a day) before every request, retries included.
- Settings read on every call, so a change needs no restart.
- Errors name the endpoint, bucket and key, never the keys.

## Development

The SDK `github.com/grodt-app/grodt/sdk` lives in the `sdk/` folder of the `grodt-app/grodt` repository. This plugin
needs SDK v1 and plugin API 2 (`apiVersion` 2 in `manifest.json`). `go.mod` requires it by its tag (`v1.0.0`, tag
`sdk/v1.0.0`). Until that tag exists, or to build against an SDK you are changing, use a **Go workspace that is not
committed** (`go.work` is in `.gitignore`):

```sh
cat > go.work <<'EOF'
go 1.27.5

use .

replace github.com/grodt-app/grodt/sdk => /path/to/grodt/sdk
EOF
```

`go.mod` therefore never carries a `replace`, and nothing has to be taken out before a release. (`use /path/to/sdk`
does not work in place of the `replace`: Go still looks for the tag.) Without a `go.work` file, Go fetches the SDK by
its tag, and `go mod tidy` writes `go.sum`. With a `go.work` against an SDK not tagged yet, do not
run `go mod tidy` or `go get`, which ignore the workspace and look for the tag: add a module the SDK already requires
by hand, such as `go mod edit -require=github.com/shopspring/decimal@v1.6.0` (the plugin guide, "Start").

Checks, all run on your machine before you push:

```sh
gofmt -l .                   # prints nothing
go vet ./...
go test ./...                # main_test.go reads every view with the core's own strict reader
go tool grodt-plugin build . # bin/linux-arm64, bin/linux-amd64, bin/darwin-arm64
```

## Release

1. In `grodt`, tag the SDK if its tag does not exist yet, for example
   `git tag sdk/v1.0.0 && git push origin sdk/v1.0.0`.
2. Here, ignoring any `go.work`: `GOWORK=off go get github.com/grodt-app/grodt/sdk@v1.0.0 && GOWORK=off go mod tidy`.
   This sets the required version and writes the SDK's checksums into `go.sum`. Commit both files.
3. Set `version` in `manifest.json` to the new version, for example `0.1.0`, and commit.
4. Add a section `## X.Y.Z` to `CHANGELOG.md` with what changed, and commit: the release workflow fails without it.
5. Tag and push: `git tag v0.1.0 && git push origin v0.1.0`.

The workflow `release.yml` checks that the tag is `v` plus the manifest's version. It runs vet and the tests, builds
the three binaries with `go tool grodt-plugin build .`, and attaches `s3-v0.1.0.tar.gz` (the folder `s3/`
with `manifest.json` and `bin/`, named from the manifest's id) to the release. The workflow
`ci.yml` runs the same checks on every push and pull request to `main` and on demand.

## License

MIT: see [LICENSE](LICENSE).
