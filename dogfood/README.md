# dogfood: live DB runbook for audio on PR #6824

Fork-only. Never push this directory to bob's `audio` branch (upstream wants
no audio docs there).

The live instance is `stash/stash-0` on `gir` (manifest in the fluxing repo,
`apps/base/stash/statefulset.yaml`). Its DB is the hostPath
`/srv/stash-home/.stash/stash-go.sqlite`, blobs stored in the DB.

Background decisions (git-issues, map "Audio via upstream PR #6824"):
`live-db-audio-conversion` (the script), `pr6824-migration-number` (the
numbering and the runbook steps below).

## 1. One-time conversion (fork audio -> #6824)

`convert-fork-audio.sql` turns a fork schema-88 DB (upstream 85 + the fork's
86_audio_tables, 87_audio_markers, 88_audio_captions) into the schema a
develop + `audio` build expects (upstream 86 + 87, then audio at 88). It runs
in one transaction:

1. guard: version is 88, not dirty, upstream 86 not applied, fork
   `audio_files.channels` present;
2. rename the fork tables to `fork_*` and drop their indexes (the names
   collide with #6824's);
3. replay upstream 86 and 87 and the audio migration, verbatim;
4. copy rows across, keeping audio IDs and the autoincrement high-water mark;
5. guard: every table's row count matches its fork source;
6. drop `fork_*` (markers and captions with them), set the version.

Dropped on purpose: `audio_files.channels`, audio markers and captions, view/o
dates with a NULL `audio_id`. `studio_id` and `code` start NULL. Covers
(`cover_blob`) are kept; no cover generation afterwards.

Table mapping:

| fork | #6824 |
|---|---|
| audios | audios (+ studio_id, code = NULL) |
| audio_files | audio_files (bitrate -> bit_rate, channels dropped) |
| audios_files | audios_files |
| audio_performers | performers_audios |
| audio_tags | audios_tags |
| audios_view_dates.view_date | audios_play_dates.play_date |
| audios_o_dates | audios_o_dates |
| audio_urls | audio_urls |
| audio_markers(+_tags), audio_captions | dropped |

### Before cutover: refresh the embedded audio SQL

The script embeds the audio migration as it stands on `audio`. If the
migration changed or was renumbered since, re-copy it and fix the version in
the final `UPDATE schema_migrations`. This must print nothing:

```bash
cd /Users/myers/x/stash
N=$(git ls-tree --name-only audio pkg/sqlite/migrations/ | grep '_audio.up.sql$')
diff <(git show "audio:$N" | awk 1) \
     <(sed -n '/^-- BEGIN audio migration$/,/^-- END audio migration$/p' dogfood/convert-fork-audio.sql | sed '1d;$d')
```

If develop gained migrations past 87 before cutover, the script must also
replay those (same pattern as the 86/87 blocks) before the audio block.

### Rehearse on a copy

```bash
cd /Users/myers/x/stash/.local
mkdir -p convert-test
/bin/cp -c live-db/stash-go.sqlite convert-test/stash-go.sqlite   # APFS clone, instant
sqlite3 -bail convert-test/stash-go.sqlite < ../dogfood/convert-fork-audio.sql
```

Check: `schema_migrations` = 88|0; per-table counts equal the fork's;
`PRAGMA foreign_key_check` is empty; the `sqlite_master` dump equals a fresh
DB created by the same build. Then start the build on it: it must not run any
migration, and a scan of the library adds 0 audios and 0 files.

### Cutover (with the first rebuilt stashcoder42-main image)

1. Scale stash-0 to 0 (`kubectl -n stash scale statefulset stash --replicas=0`).
2. Back up on gir:
   `sqlite3 /srv/stash-home/.stash/stash-go.sqlite ".backup /srv/stash-home/.stash/pre-audio-convert.sqlite"`.
3. Copy `convert-fork-audio.sql` to gir and run
   `sqlite3 -bail /srv/stash-home/.stash/stash-go.sqlite < convert-fork-audio.sql`.
   Exit status must be 0. On non-zero nothing changed: stop and investigate.
4. Point the manifest at the new image, scale back to 1, check the log says no
   migration was needed, and spot-check an audio (cover, performers, play
   history, playback).

### Rollback

Scale to 0, copy `pre-audio-convert.sqlite` back over `stash-go.sqlite`
(delete any `-wal`/`-shm` beside it), revert the manifest to the old image,
scale to 1. Audio activity since the backup is lost.

## 2. Renumbering after a develop sync

Audio stays one migration at develop_max+1. When a develop sync brings k new
upstream migrations, audio moves from N to N+k (file rename and
`appSchemaVersion`, the same on bob's `audio` and on stashcoder42-main). The
live DB, already at N, then lacks upstream's new migrations. At deploy:

1. Scale stash-0 to 0 and back up (as in cutover step 2).
2. Run each new upstream migration's `.up.sql` by hand, in order, in one
   transaction:
   `( echo 'BEGIN;'; cat <files>; echo 'UPDATE schema_migrations SET version = <N+k>, dirty = 0;'; echo 'COMMIT;' ) | sqlite3 -bail stash-go.sqlite`
3. Roll the new image and confirm it starts without migrating.

Upstream never uses `IF NOT EXISTS` and the audio SQL has no down path, so
rewinding the version and letting the app migrate is not an option.

## 3. Review-driven schema deltas

Review fixes edit the audio migration in place (upstream wants one file). The
live DB already ran the old version, so each such change ships with a matching
`ALTER TABLE` / `DROP ...` delta, run by hand at the next deploy the same way
as step 2 (backup, one transaction, version unchanged unless it was also
renumbered). Keep the deltas next to this README as
`delta-<yyyymmdd>-<what>.sql` until upstream merges.

## 4. Migrations with a Go hook

If a new upstream migration registers a Go post-migration (as 78 and 84 did),
the SQL-only steps above cannot replay it. Plan that sync on its own before
deploying it: rewinding the version so the app migrates would also re-run the
audio migration, which fails on the existing tables.

## 5. When upstream merges #6824

Its number wins. Use step 2 one last time to move the live DB to upstream's
audio number, and drop this directory.
