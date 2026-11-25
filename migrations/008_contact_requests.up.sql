CREATE TABLE `contact_requests` (
    `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    `kind` ENUM('takedown', 'opt_out', 'correction', 'link_report', 'general', 'data_removal') NOT NULL,
    `name` VARCHAR(255) NULL,
    `email` VARCHAR(254) NULL,
    `message` TEXT NULL,
    `url` VARCHAR(2048) NULL,
    `status` ENUM('open', 'resolved', 'dismissed') NOT NULL DEFAULT 'open',
    `created_at` DATETIME NOT NULL,
    `resolved_by_user_id` VARCHAR(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin NULL,
    `resolved_at` DATETIME NULL,
    `resolution_note` TEXT NULL,
    PRIMARY KEY (`id`),
    INDEX `idx_status_created` (`status`, `created_at`, `id`),
    CONSTRAINT `fk_contact_requests_resolved_by_user_id` FOREIGN KEY (`resolved_by_user_id`) REFERENCES `users` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
