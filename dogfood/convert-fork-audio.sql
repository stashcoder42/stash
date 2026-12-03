-- convert-fork-audio.sql
--
-- One-time conversion of the live stash DB from the fork's audio schema
-- (feat/audios: upstream 85 + fork 86_audio_tables, 87_audio_markers,
-- 88_audio_captions; schema_migrations.version = 88) to upstream develop +
-- PR #6824's audio schema (upstream 86 + 87, then audio at 88).
--
-- Run it with the stash server STOPPED, against a backup-protected DB:
--
--   sqlite3 -bail stash-go.sqlite < dogfood/convert-fork-audio.sql
--
-- Everything runs in one transaction. -bail stops at the first error, and
-- the open transaction rolls back when sqlite3 exits, so a failed run leaves
-- the DB exactly as it was. See dogfood/README.md for the runbook.
--
-- Audio IDs are kept. Dropped on purpose: audio_files.channels, all audio
-- markers and captions (0 rows live at decision time), view/o dates whose
-- audio_id is NULL. studio_id and code start NULL.

PRAGMA foreign_keys = ON;

BEGIN IMMEDIATE;

-- Guard: only a fork schema-88 DB that has not been converted yet.
-- A CHECK failure aborts the run. Upstream 86/87 below would also fail on
-- an already-converted DB (duplicate column), and the renames fail if the
-- fork tables are missing.
CREATE TEMP TABLE convert_guard (ok integer NOT NULL CHECK (ok = 1));
INSERT INTO convert_guard
  SELECT (SELECT count(*) FROM schema_migrations WHERE version = 88 AND NOT dirty) = 1
     AND (SELECT count(*) FROM schema_migrations) = 1
     AND (SELECT count(*) FROM pragma_table_info('scenes') WHERE name = 'production_date') = 0
     AND (SELECT count(*) FROM pragma_table_info('audio_files') WHERE name = 'channels') = 1;

-- 1. Move the fork tables out of the way.
ALTER TABLE `audios`            RENAME TO `fork_audios`;
ALTER TABLE `audio_files`       RENAME TO `fork_audio_files`;
ALTER TABLE `audios_files`      RENAME TO `fork_audios_files`;
ALTER TABLE `audio_performers`  RENAME TO `fork_audio_performers`;
ALTER TABLE `audio_tags`        RENAME TO `fork_audio_tags`;
ALTER TABLE `audios_view_dates` RENAME TO `fork_audios_view_dates`;
ALTER TABLE `audios_o_dates`    RENAME TO `fork_audios_o_dates`;
ALTER TABLE `audio_urls`        RENAME TO `fork_audio_urls`;
ALTER TABLE `audio_markers`     RENAME TO `fork_audio_markers`;
ALTER TABLE `audio_markers_tags` RENAME TO `fork_audio_markers_tags`;
ALTER TABLE `audio_captions`    RENAME TO `fork_audio_captions`;

-- Index names survive a table rename; several collide with #6824's.
DROP INDEX `index_audios_title`;
DROP INDEX `index_audios_date`;
DROP INDEX `index_audios_rating`;
DROP INDEX `index_audios_files_audio_id`;
DROP INDEX `index_audios_files_file_id`;
DROP INDEX `unique_index_audios_files_on_primary`;
DROP INDEX `index_audio_performers_audio_id`;
DROP INDEX `index_audio_performers_performer_id`;
DROP INDEX `index_audio_tags_audio_id`;
DROP INDEX `index_audio_tags_tag_id`;
DROP INDEX `index_audios_view_dates`;
DROP INDEX `index_audios_o_dates`;
DROP INDEX `audio_urls_url`;
DROP INDEX `index_audio_markers_on_audio_id`;
DROP INDEX `index_audio_markers_on_primary_tag_id`;
DROP INDEX `index_audio_markers_tags_on_tag_id`;
DROP INDEX `index_audio_markers_tags_on_audio_marker_id`;

-- 2a. Upstream 86_scene_production_date.up.sql (verbatim).
-- BEGIN upstream 86
ALTER TABLE `scenes` ADD COLUMN `production_date` date;
ALTER TABLE `scenes` ADD COLUMN `production_date_precision` TINYINT;
-- END upstream 86

-- 2b. Upstream 87_file_missing_since.up.sql (verbatim).
-- BEGIN upstream 87
ALTER TABLE `files` ADD COLUMN `missing_since` datetime;
CREATE INDEX `files_missing_since_index` ON `files` (`missing_since`) WHERE `missing_since` IS NOT NULL;

ALTER TABLE `folders` ADD COLUMN `missing_since` datetime;
CREATE INDEX `folders_missing_since_index` ON `folders` (`missing_since`) WHERE `missing_since` IS NOT NULL;
-- END upstream 87

-- 2c. #6824's audio migration (verbatim from the audio branch,
-- pkg/sqlite/migrations/88_audio.up.sql). Re-copy it at cutover; the
-- README has the diff check.
-- BEGIN audio migration
--------------------------------------------
-- audios definition
--
CREATE TABLE "audios" (
    `id` integer not null primary key autoincrement,
    `title` varchar(255),
    `details` text,
    `date` date,
    "date_precision" TINYINT,
    `rating` tinyint,
    `studio_id` integer,
    `organized` boolean not null default '0',
    `code` text,
    `resume_time` float not null default 0,
    `play_duration` float not null default 0,
    `cover_blob` varchar(255),
    `created_at` datetime not null,
    `updated_at` datetime not null,
    foreign key(`studio_id`) references `studios`(`id`) on delete SET NULL,
    foreign key(`cover_blob`) references `blobs`(`checksum`) on delete SET NULL
);
CREATE INDEX `index_audios_on_studio_id` on `audios` (`studio_id`);
--------------------------------------------
-- audios_o_dates definition
--
CREATE TABLE "audios_o_dates" (
    `audio_id` integer not null,
    `o_date` datetime not null,
    foreign key(`audio_id`) references `audios`(`id`) on delete CASCADE
);
CREATE INDEX `index_audios_o_dates` ON `audios_o_dates` (`audio_id`);
--------------------------------------------
-- audios_tags definition
--
CREATE TABLE "audios_tags" (
    `audio_id` integer,
    `tag_id` integer,
    foreign key(`audio_id`) references `audios`(`id`) on delete CASCADE,
    foreign key(`tag_id`) references `tags`(`id`) on delete CASCADE,
    PRIMARY KEY(`audio_id`, `tag_id`)
);
CREATE INDEX `index_audios_tags_on_tag_id` on `audios_tags` (`tag_id`);
--------------------------------------------
-- audios_play_dates definition
--
CREATE TABLE "audios_play_dates" (
    `audio_id` integer not null,
    `play_date` datetime not null,
    foreign key(`audio_id`) references `audios`(`id`) on delete CASCADE
);
CREATE INDEX `index_audios_play_dates` ON `audios_play_dates` (`audio_id`);
--------------------------------------------
-- groups_audios definition
--
CREATE TABLE "groups_audios" (
    "group_id" integer,
    `audio_id` integer,
    `audio_index` tinyint,
    foreign key("group_id") references "groups"(`id`) on delete cascade,
    foreign key(`audio_id`) references `audios`(`id`) on delete cascade,
    PRIMARY KEY("group_id", `audio_id`)
);
CREATE INDEX `index_groups_audios_on_audio_id` on "groups_audios" (`audio_id`);
--------------------------------------------
-- audios_galleries definition
--
CREATE TABLE `audios_galleries` (
    `audio_id` integer NOT NULL,
    `gallery_id` integer NOT NULL,
    foreign key(`audio_id`) references `audios`(`id`) on delete CASCADE,
    foreign key(`gallery_id`) references `galleries`(`id`) on delete CASCADE,
    PRIMARY KEY(`audio_id`, `gallery_id`)
);
CREATE INDEX `index_audios_galleries_on_gallery_id` ON `audios_galleries` (`gallery_id`);
--------------------------------------------
-- performers_audios definition
--
CREATE TABLE "performers_audios" (
    `performer_id` integer,
    `audio_id` integer,
    foreign key(`performer_id`) references `performers`(`id`) on delete CASCADE,
    foreign key(`audio_id`) references `audios`(`id`) on delete CASCADE,
    PRIMARY KEY (`audio_id`, `performer_id`)
);
CREATE INDEX `index_performers_audios_on_performer_id` on `performers_audios` (`performer_id`);
--------------------------------------------
-- audio_custom_fields definition
--
CREATE TABLE `audio_custom_fields` (
    `audio_id` integer NOT NULL,
    `field` varchar(64) NOT NULL,
    `value` BLOB NOT NULL,
    PRIMARY KEY (`audio_id`, `field`),
    foreign key(`audio_id`) references `audios`(`id`) on delete CASCADE
);
CREATE INDEX `index_audio_custom_fields_field_value` ON `audio_custom_fields` (`field`, `value`);
--------------------------------------------
-- audio_urls definition
--
CREATE TABLE `audio_urls` (
    `audio_id` integer NOT NULL,
    `position` integer NOT NULL,
    `url` varchar(255) NOT NULL,
    foreign key(`audio_id`) references `audios`(`id`) on delete CASCADE,
    PRIMARY KEY(`audio_id`, `position`, `url`)
);
CREATE INDEX `audio_urls_url` on `audio_urls` (`url`);
--------------------------------------------
-- audios_files definition
--
CREATE TABLE `audios_files` (
    `audio_id` integer NOT NULL,
    `file_id` integer NOT NULL,
    `primary` boolean NOT NULL,
    foreign key(`audio_id`) references `audios`(`id`) on delete CASCADE,
    foreign key(`file_id`) references `files`(`id`) on delete CASCADE,
    PRIMARY KEY(`audio_id`, `file_id`)
);
CREATE INDEX `index_audios_files_file_id` ON `audios_files` (`file_id`);
CREATE UNIQUE INDEX `unique_index_audios_files_on_primary` on `audios_files` (`audio_id`)
WHERE `primary` = 1;
--------------------------------------------
-- audio_files definition
--

CREATE TABLE `audio_files` (
    `file_id` integer NOT NULL primary key,
    `duration` float NOT NULL,
    `format` varchar(255) NOT NULL,
    `audio_codec` varchar(255) NOT NULL,
    `sample_rate` integer NOT NULL,
    `bit_rate` integer NOT NULL,
    foreign key(`file_id`) references `files`(`id`) on delete CASCADE
);
-- END audio migration

-- 3. Copy the rows across, keeping audio IDs.
INSERT INTO `audios`
  (`id`, `title`, `details`, `date`, `date_precision`, `rating`, `studio_id`,
   `organized`, `code`, `resume_time`, `play_duration`, `cover_blob`,
   `created_at`, `updated_at`)
SELECT `id`, `title`, `details`, `date`, `date_precision`, `rating`, NULL,
   `organized`, NULL, `resume_time`, `play_duration`, `cover_blob`,
   `created_at`, `updated_at`
FROM `fork_audios`;

-- Keep the fork's autoincrement high-water mark so deleted IDs are not reused.
UPDATE sqlite_sequence
   SET seq = max(seq, (SELECT seq FROM sqlite_sequence WHERE name = 'fork_audios'))
 WHERE name = 'audios';

INSERT INTO `audio_files`
  (`file_id`, `duration`, `format`, `audio_codec`, `sample_rate`, `bit_rate`)
SELECT `file_id`, `duration`, `format`, `audio_codec`, `sample_rate`, `bitrate`
FROM `fork_audio_files`;

INSERT INTO `audios_files` (`audio_id`, `file_id`, `primary`)
SELECT `audio_id`, `file_id`, `primary` FROM `fork_audios_files`;

INSERT INTO `performers_audios` (`performer_id`, `audio_id`)
SELECT `performer_id`, `audio_id` FROM `fork_audio_performers`;

INSERT INTO `audios_tags` (`audio_id`, `tag_id`)
SELECT `audio_id`, `tag_id` FROM `fork_audio_tags`;

INSERT INTO `audios_play_dates` (`audio_id`, `play_date`)
SELECT `audio_id`, `view_date` FROM `fork_audios_view_dates`
WHERE `audio_id` IS NOT NULL;

INSERT INTO `audios_o_dates` (`audio_id`, `o_date`)
SELECT `audio_id`, `o_date` FROM `fork_audios_o_dates`
WHERE `audio_id` IS NOT NULL;

INSERT INTO `audio_urls` (`audio_id`, `position`, `url`)
SELECT `audio_id`, `position`, `url` FROM `fork_audio_urls`;

-- Guard: every row made it across (NULL-audio date rows excepted).
DELETE FROM convert_guard;
INSERT INTO convert_guard SELECT
      (SELECT count(*) FROM `audios`)            = (SELECT count(*) FROM `fork_audios`)
  AND (SELECT count(cover_blob) FROM `audios`)   = (SELECT count(cover_blob) FROM `fork_audios`)
  AND (SELECT count(*) FROM `audio_files`)       = (SELECT count(*) FROM `fork_audio_files`)
  AND (SELECT count(*) FROM `audios_files`)      = (SELECT count(*) FROM `fork_audios_files`)
  AND (SELECT count(*) FROM `performers_audios`) = (SELECT count(*) FROM `fork_audio_performers`)
  AND (SELECT count(*) FROM `audios_tags`)       = (SELECT count(*) FROM `fork_audio_tags`)
  AND (SELECT count(*) FROM `audios_play_dates`) = (SELECT count(audio_id) FROM `fork_audios_view_dates`)
  AND (SELECT count(*) FROM `audios_o_dates`)    = (SELECT count(audio_id) FROM `fork_audios_o_dates`)
  AND (SELECT count(*) FROM `audio_urls`)        = (SELECT count(*) FROM `fork_audio_urls`);

-- 4. Drop the fork tables (markers and captions go with them).
DROP TABLE `fork_audio_captions`;
DROP TABLE `fork_audio_markers_tags`;
DROP TABLE `fork_audio_markers`;
DROP TABLE `fork_audio_urls`;
DROP TABLE `fork_audios_o_dates`;
DROP TABLE `fork_audios_view_dates`;
DROP TABLE `fork_audio_tags`;
DROP TABLE `fork_audio_performers`;
DROP TABLE `fork_audios_files`;
DROP TABLE `fork_audio_files`;
DROP TABLE `fork_audios`;
DELETE FROM sqlite_sequence WHERE name LIKE 'fork\_%' ESCAPE '\';

-- Set the version to the audio migration's number (88 on today's develop
-- tip; change it when a develop sync renumbers audio, see the README).
UPDATE schema_migrations SET version = 88, dirty = 0;

DROP TABLE temp.convert_guard;

COMMIT;
