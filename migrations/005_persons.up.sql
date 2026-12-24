CREATE TABLE `persons` (
    `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    `slug` VARCHAR(191) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    `name` VARCHAR(255) NOT NULL,
    `sort_name` VARCHAR(255) NOT NULL,
    `sort_letter` CHAR(1) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    `kind` ENUM('community_bard', 'historical', 'group') NOT NULL,
    `status` ENUM('active', 'deceased', 'prefers_no_page') NOT NULL DEFAULT 'active',
    `notes_md` TEXT NULL,
    `licensing_notes_md` TEXT NULL,
    `licensing_status` ENUM('known', 'unknown') NOT NULL DEFAULT 'unknown',
    `is_stub` BOOL NOT NULL DEFAULT FALSE,
    `current_revision_id` BIGINT UNSIGNED NULL,
    `legacy_wiki_pageid` INT UNSIGNED NULL,
    `legacy_title` VARCHAR(255) NULL,
    PRIMARY KEY (`id`),
    UNIQUE INDEX `idx_slug` (`slug`),
    UNIQUE INDEX `idx_legacy_wiki_pageid` (`legacy_wiki_pageid`),
    FULLTEXT INDEX `idx_ft_name` (`name`),
    INDEX `idx_sort_letter_name` (`sort_letter`, `sort_name`, `id`),
    INDEX `idx_sort_name` (`sort_name`, `id`),
    CONSTRAINT `fk_persons_current_revision_id` FOREIGN KEY (`current_revision_id`) REFERENCES `revisions` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE `person_aliases` (
    `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    `person_id` BIGINT UNSIGNED NOT NULL,
    `name` VARCHAR(255) NOT NULL,
    `kind` ENUM('legal', 'sca') NOT NULL,
    PRIMARY KEY (`id`),
    UNIQUE INDEX `idx_person_name` (`person_id`, `name`),
    FULLTEXT INDEX `idx_ft_name` (`name`),
    CONSTRAINT `fk_person_aliases_person_id` FOREIGN KEY (`person_id`) REFERENCES `persons` (`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE `person_roles` (
    `person_id` BIGINT UNSIGNED NOT NULL,
    `role` ENUM('singer', 'songwriter', 'musician', 'instrumentalist', 'storyteller', 'poet', 'jester', 'dancer')
        NOT NULL,
    PRIMARY KEY (`person_id`, `role`),
    INDEX `idx_role` (`role`),
    CONSTRAINT `fk_person_roles_person_id` FOREIGN KEY (`person_id`) REFERENCES `persons` (`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE `person_affiliations` (
    `person_id` BIGINT UNSIGNED NOT NULL,
    `term_id` BIGINT UNSIGNED NOT NULL,
    PRIMARY KEY (`person_id`, `term_id`),
    INDEX `idx_term` (`term_id`),
    CONSTRAINT `fk_person_affiliations_person_id` FOREIGN KEY (`person_id`) REFERENCES `persons` (`id`)
        ON DELETE CASCADE,
    CONSTRAINT `fk_person_affiliations_term_id` FOREIGN KEY (`term_id`) REFERENCES `terms` (`id`) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
