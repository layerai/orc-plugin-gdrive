# ORC plugin for Google Drive

The Google Drive plugin for [ORC](https://github.com/layerai/orc), the Open Runtime for Creatives.
It publishes a project's deliverables to a Drive folder, so the people who place them, review them
or upload them elsewhere find every current version in one place.

> Status: early. The plugin is a publisher.

## Use it

```yaml
# project.yaml
plugins:
  gdrive: { source: layerai/orc-plugin-gdrive, version: "~> 0.1", config: { folder: 1AbC...xyz } }
routes:
  publish:
    "*": gdrive
```

`folder` is the ID of the folder to publish into: the last part of its URL,
`https://drive.google.com/drive/folders/<folder>`. It can be in My Drive or a shared drive. To
send only some deliverables to Drive, route their targets (`"meta.*": gdrive`), or set
`publish_with: gdrive` on a deliverable.

```sh
gcloud auth login --enable-gdrive-access
export ORC_CREDENTIAL_GOOGLE=$(gcloud auth print-access-token)
orc init      # installs the plugin and shows what it asks for
orc publish
```

`orc init` asks you to approve what the plugin may do:

- **Hosts:** `www.googleapis.com`, the Drive API, which also takes the uploads.
- **Credential:** `google`, an OAuth 2.0 access token with the Drive scope
  (`https://www.googleapis.com/auth/drive`), sent as `Authorization: Bearer <token>`.

Any access token with that scope works, such as one for a service account the folder is shared
with. Access tokens last an hour, so get a fresh one for each run. orc adds it to the plugin's
requests itself; the plugin never sees it.

## What it publishes

Each deliverable instance is published under its creative name, as orc's own export names it:

| Instance | On Drive |
| --- | --- |
| One file | A file in the folder: `ff_ua_video_meta_en_reward_v2.mp4` |
| Several files | A folder of that name in the folder, holding `..._v2_1.png`, `..._v2_2.png` and on |

Its description says where it came from and lists the text it ships with, by field:

```
ff_ua_video_meta_en_reward_v2 for meta.reels, published by orc from deliverable.ua_video[meta.reels,en,reward]

primary_text: The festival is here
```

orc streams the files from its store straight to Drive's resumable upload; they never pass
through the plugin.

When a deliverable changes, `orc publish` uploads the new version and moves the previous one to
the trash. When it leaves the project, or its `expires_with` date passes, it goes to the trash
too, where it can still be restored for 30 days. Files in the folder that orc did not publish are
left alone.

## Develop

```sh
go test ./...        # unit tests, and an end-to-end test of orc publishing to a fake of Drive
GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o plugin.wasm .
```

The end-to-end test builds the plugin with `-tags orctest`, which lets the config point it at a
local server (`test_url`); release builds have no such setting. Point a project at a build with
`path:` instead of `source:` to try it:

```yaml
plugins:
  gdrive: { path: ../orc-plugin-gdrive/plugin.wasm, config: { folder: 1AbC...xyz } }
```

## License

[Apache License 2.0](LICENSE).
