-- 本文件由 cmd/cli 的一次性生成器从 Go 行结构导出，**请勿手工编辑**。
--
-- 为什么建库要用 SQL 而不是运行时的 AutoMigrate：
--   1. 零列变更口径下，表结构是**冻结的契约**，冻结的东西就该存成文本、进版本库、
--      可 review；每次运行时从 Go 结构推导，等于让「当前代码长什么样」决定「库长什么样」。
--   2. M6 删掉 models 之后，Go 侧不再有任何地方持有「全表」这一概念，
--      AutoMigrate 无处可依。
--
-- 生成来源：当前 models 的全部行结构（AutoMigrate 后 SHOW CREATE TABLE）。
-- 一致性保障：internal/platform/mysql/schema_contract_integration_test.go 会把本文件
-- 应用到一个空库，再与各模块自持的行结构逐列比对。

CREATE TABLE IF NOT EXISTS `ai_provider_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `name` varchar(64) NOT NULL,
  `vendor` varchar(32) NOT NULL,
  `model` varchar(128) NOT NULL,
  `enabled` tinyint(1) DEFAULT NULL,
  `config` longtext NOT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_ai_provider_models_enabled` (`enabled`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `article_ai_score_record_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `article_id` bigint unsigned NOT NULL,
  `user_id` bigint unsigned NOT NULL,
  `title_snapshot` varchar(256) NOT NULL,
  `content_hash` varchar(64) NOT NULL,
  `content_length` bigint DEFAULT '0',
  `article_updated_at_snapshot` datetime(3) DEFAULT NULL,
  `ai_total_score` bigint DEFAULT '0',
  `total_score` bigint DEFAULT '0',
  `score_level` varchar(32) DEFAULT NULL,
  `article_type` varchar(32) DEFAULT NULL,
  `dimensions_json` longtext NOT NULL,
  `main_issues_json` longtext NOT NULL,
  `overall_comment` longtext,
  `provider` varchar(32) DEFAULT NULL,
  `model_name` varchar(64) DEFAULT NULL,
  `prompt_version` varchar(32) DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_article_ai_score_record_models_article_id` (`article_id`),
  KEY `idx_article_ai_score_record_models_user_id` (`user_id`),
  KEY `idx_article_ai_score_record_models_content_hash` (`content_hash`),
  KEY `idx_article_ai_score_record_models_total_score` (`total_score`),
  KEY `idx_ai_score_article_created` (`article_id`,`created_at` DESC,`id` DESC)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `article_digg_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `article_id` bigint unsigned DEFAULT NULL,
  `user_id` bigint unsigned DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_article_digg` (`article_id`,`user_id`),
  KEY `fk_article_digg_models_user_model` (`user_id`),
  CONSTRAINT `fk_article_digg_models_article_model` FOREIGN KEY (`article_id`) REFERENCES `article_models` (`id`),
  CONSTRAINT `fk_article_digg_models_user_model` FOREIGN KEY (`user_id`) REFERENCES `user_models` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `article_hot_top_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `article_id` bigint unsigned NOT NULL,
  `sort_order` bigint NOT NULL DEFAULT '0',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_article_hot_top` (`article_id`),
  CONSTRAINT `fk_article_hot_top_models_article_model` FOREIGN KEY (`article_id`) REFERENCES `article_models` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `article_message_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `type` tinyint DEFAULT NULL,
  `receiver_id` bigint unsigned DEFAULT NULL,
  `action_user_id` bigint unsigned DEFAULT NULL,
  `action_user_nickname` longtext,
  `action_user_avatar` longtext,
  `content` text,
  `article_id` bigint unsigned DEFAULT NULL,
  `comment_id` bigint unsigned DEFAULT NULL,
  `article_title` longtext,
  `link_title` varchar(128) DEFAULT NULL,
  `link_herf` varchar(256) DEFAULT NULL,
  `is_read` tinyint(1) DEFAULT '0',
  `read_at` datetime(3) DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_msg_receiver_read_created` (`receiver_id`,`is_read`),
  KEY `idx_article_message_models_action_user_id` (`action_user_id`),
  KEY `idx_msg_receiver_read_ts` (`receiver_id`,`is_read`,`deleted_at`,`created_at` DESC,`id` DESC)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `article_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `title` varchar(256) DEFAULT NULL,
  `abstract` varchar(256) DEFAULT NULL,
  `content` longtext,
  `category_id` bigint unsigned DEFAULT NULL,
  `cover` varchar(256) DEFAULT NULL,
  `author_id` bigint unsigned DEFAULT NULL,
  `view_count` bigint DEFAULT '0',
  `digg_count` bigint DEFAULT '0',
  `comment_count` bigint DEFAULT '0',
  `favor_count` bigint DEFAULT '0',
  `comments_toggle` tinyint(1) DEFAULT '1',
  `publish_status` tinyint DEFAULT '0',
  `visibility_status` varchar(32) DEFAULT 'visible',
  `submitted_at` datetime(3) DEFAULT NULL,
  `reviewed_at` datetime(3) DEFAULT NULL,
  `reviewed_by` bigint unsigned DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_article_models_category_id` (`category_id`),
  KEY `idx_article_models_author_id` (`author_id`),
  KEY `idx_article_models_publish_status` (`publish_status`),
  KEY `idx_article_models_visibility_status` (`visibility_status`),
  KEY `idx_article_models_reviewed_by` (`reviewed_by`),
  KEY `idx_article_public_created` (`publish_status`,`visibility_status`,`deleted_at`,`created_at` DESC,`id` DESC),
  KEY `idx_article_author_created` (`author_id`,`deleted_at`,`created_at` DESC,`id` DESC),
  KEY `idx_article_author_views` (`author_id`,`deleted_at`,`view_count` DESC,`id` DESC),
  KEY `idx_article_status_updated` (`publish_status`,`deleted_at`,`updated_at`),
  CONSTRAINT `fk_article_models_user_model` FOREIGN KEY (`author_id`) REFERENCES `user_models` (`id`),
  CONSTRAINT `fk_category_models_article_list` FOREIGN KEY (`category_id`) REFERENCES `category_models` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `article_review_log_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `task_id` bigint unsigned NOT NULL,
  `article_id` bigint unsigned NOT NULL,
  `operator_id` bigint unsigned NOT NULL,
  `action` varchar(32) NOT NULL,
  `from_status` varchar(32) DEFAULT NULL,
  `to_status` varchar(32) DEFAULT NULL,
  `reason` varchar(500) DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_article_review_log_models_task_id` (`task_id`),
  KEY `idx_article_review_log_models_article_id` (`article_id`),
  KEY `idx_article_review_log_models_operator_id` (`operator_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `article_review_task_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `article_id` bigint unsigned NOT NULL,
  `author_id` bigint unsigned NOT NULL,
  `article_title` varchar(256) NOT NULL,
  `author_name` varchar(32) NOT NULL,
  `article_publish_status` tinyint DEFAULT '0',
  `stage` varchar(16) NOT NULL DEFAULT 'manual',
  `source` varchar(16) NOT NULL,
  `status` varchar(16) NOT NULL DEFAULT 'pending',
  `reason` varchar(500) DEFAULT NULL,
  `approve_note` varchar(255) DEFAULT NULL,
  `reviewed_at` datetime(3) DEFAULT NULL,
  `reviewed_by` bigint unsigned DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_article_review_task_models_article_id` (`article_id`),
  KEY `idx_article_review_task_models_author_id` (`author_id`),
  KEY `idx_article_review_task_models_article_publish_status` (`article_publish_status`),
  KEY `idx_article_review_task_models_status` (`status`),
  KEY `idx_article_review_task_models_reviewed_by` (`reviewed_by`),
  KEY `idx_review_task_status_del_created` (`status`,`deleted_at`,`created_at`,`id`),
  KEY `idx_review_task_article_status_del` (`article_id`,`status`,`deleted_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `article_tag_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `article_id` bigint unsigned DEFAULT NULL,
  `tag_id` bigint unsigned DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_article_tag` (`article_id`,`tag_id`),
  KEY `idx_article_tag_article` (`article_id`),
  KEY `idx_article_tag_tag` (`tag_id`),
  CONSTRAINT `fk_article_tag_models_article` FOREIGN KEY (`article_id`) REFERENCES `article_models` (`id`),
  CONSTRAINT `fk_article_tag_models_tag` FOREIGN KEY (`tag_id`) REFERENCES `tag_models` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `banner_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `show` tinyint(1) DEFAULT NULL,
  `cover` longtext,
  `href` longtext,
  `title` varchar(256) DEFAULT NULL,
  PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `category_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `title` varchar(256) DEFAULT NULL,
  `user_id` bigint unsigned DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_category_user_title` (`user_id`,`title`),
  KEY `idx_category_models_user_id` (`user_id`),
  CONSTRAINT `fk_category_models_user_model` FOREIGN KEY (`user_id`) REFERENCES `user_models` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `cdc_dead_letter` (
  `id` bigint unsigned NOT NULL,
  `stream` varchar(32) NOT NULL,
  `cdc_job_id` varchar(255) NOT NULL,
  `source_table` varchar(128) NOT NULL,
  `action` varchar(32) NOT NULL,
  `target_key` varchar(255) DEFAULT NULL,
  `payload_json` longtext NOT NULL,
  `retry_count` bigint NOT NULL DEFAULT '0',
  `status` varchar(32) NOT NULL,
  `error_code` varchar(64) DEFAULT NULL,
  `error_msg` text,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_cdc_dlq_stream_job` (`stream`,`cdc_job_id`),
  KEY `idx_cdc_dlq_stream_status_created` (`stream`,`status`,`created_at`),
  KEY `idx_cdc_dlq_job_id` (`cdc_job_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `chat_msg_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `sender_id` bigint unsigned DEFAULT NULL,
  `receiver_id` bigint unsigned DEFAULT NULL,
  `session_id` varchar(64) NOT NULL,
  `content` longtext,
  `send_time` datetime(3) DEFAULT NULL,
  `read_at` datetime(3) DEFAULT NULL,
  `msg_status` tinyint DEFAULT NULL,
  `msg_type` tinyint DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_chat_msg_session_time` (`session_id`,`send_time` DESC)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `chat_msg_user_state_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `msg_id` bigint unsigned NOT NULL,
  `user_id` bigint unsigned NOT NULL,
  `session_id` varchar(64) NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_chat_msg_user_state` (`msg_id`,`user_id`),
  KEY `idx_chat_msg_user_msg` (`user_id`,`msg_id`),
  KEY `idx_chat_msg_user_session_deleted` (`user_id`,`session_id`,`msg_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `chat_session_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `session_id` varchar(64) NOT NULL,
  `user_id` bigint unsigned NOT NULL,
  `receiver_id` bigint unsigned NOT NULL,
  `receiver_nickname` varchar(64) DEFAULT NULL,
  `receiver_avatar` varchar(256) DEFAULT NULL,
  `last_msg_id` bigint unsigned DEFAULT NULL,
  `last_msg_content` longtext,
  `last_msg_time` datetime(3) DEFAULT NULL,
  `clear_before_msg_id` bigint unsigned DEFAULT NULL,
  `unread_count` bigint DEFAULT NULL,
  `is_top` tinyint(1) DEFAULT NULL,
  `is_mute` tinyint(1) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_chat_session_user_receiver` (`user_id`,`receiver_id`),
  KEY `idx_chat_session_id` (`session_id`),
  KEY `idx_chat_session_user_time` (`user_id`,`last_msg_time` DESC),
  KEY `fk_chat_session_models_receiver_model` (`receiver_id`),
  CONSTRAINT `fk_chat_session_models_receiver_model` FOREIGN KEY (`receiver_id`) REFERENCES `user_models` (`id`),
  CONSTRAINT `fk_chat_session_models_user_model` FOREIGN KEY (`user_id`) REFERENCES `user_models` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- 私信屏蔽 / 拉黑（ADR-0018；本批唯一获准新增的私信表）。
-- level: 1=屏蔽（对方发不进来，历史会话仍可见） 2=拉黑（屏蔽 + 我也看不到会话）。
-- 方向性：A 对 B 的记录不影响 B 对 A；唯一键防止重复记录，软删表示解除。
CREATE TABLE IF NOT EXISTS `chat_block_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `owner_id` bigint unsigned NOT NULL,
  `blocked_id` bigint unsigned NOT NULL,
  `level` tinyint unsigned NOT NULL DEFAULT 1,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_chat_block_owner_blocked` (`owner_id`,`blocked_id`),
  KEY `idx_chat_block_blocked` (`blocked_id`),
  CONSTRAINT `fk_chat_block_models_owner` FOREIGN KEY (`owner_id`) REFERENCES `user_models` (`id`),
  CONSTRAINT `fk_chat_block_models_blocked` FOREIGN KEY (`blocked_id`) REFERENCES `user_models` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `collection_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `title` varchar(128) NOT NULL,
  `description` varchar(512) NOT NULL,
  `cover` longtext NOT NULL,
  `is_display` tinyint(1) NOT NULL DEFAULT '1',
  `sort_order` bigint NOT NULL DEFAULT '0',
  `creator_id` bigint unsigned NOT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_collection_models_is_display` (`is_display`),
  KEY `idx_collection_models_creator_id` (`creator_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- 两张按实体命名的树表（#274 expand 立项，#277 收缩为唯一形状）。
-- 归属由表名表达，不再有 owner_kind；唯一键与索引只落在 (owner_id, article_id)。
-- 文件夹节点的 article_id 为 NULL：MySQL 唯一索引里多个 NULL 互不冲突。
CREATE TABLE IF NOT EXISTS `collection_outline_node_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `owner_id` bigint unsigned NOT NULL,
  `parent_id` bigint unsigned NOT NULL DEFAULT '0',
  `kind` bigint NOT NULL,
  `title` varchar(128) NOT NULL,
  `article_id` bigint unsigned DEFAULT NULL,
  `sort_order` bigint NOT NULL DEFAULT '0',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_collection_outline_owner_article` (`owner_id`,`article_id`),
  KEY `idx_collection_outline_owner` (`owner_id`,`article_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `project_outline_node_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `owner_id` bigint unsigned NOT NULL,
  `parent_id` bigint unsigned NOT NULL DEFAULT '0',
  `kind` bigint NOT NULL,
  `title` varchar(128) NOT NULL,
  `article_id` bigint unsigned DEFAULT NULL,
  `sort_order` bigint NOT NULL DEFAULT '0',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_project_outline_owner_article` (`owner_id`,`article_id`),
  KEY `idx_project_outline_owner` (`owner_id`,`article_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- 合集 / 项目分组（ADR-0019）：两个实体各一对表 —— 分组表 + 条目归属表。
--
-- 为什么条目归属单独一张表而不是在 collection_models 上加一列 group_id：
-- 零 DDL 口径不允许给既有表加列；而且归属与组内顺序是"编排"而不是"实体属性"，
-- 分组被删时它们要整体退回未分组，放在独立表里这件事才是一次 UPDATE。
--
-- group_id = 0 表示**未分组**：未分组不是一种分组，它是"还没被放进任何分组"，
-- 不建一条永远存在的特殊行来代表它。
CREATE TABLE IF NOT EXISTS `collection_group_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `title` varchar(128) NOT NULL,
  `sort_order` bigint NOT NULL DEFAULT '0',
  PRIMARY KEY (`id`),
  KEY `idx_collection_group_models_sort` (`sort_order`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- 一个合集最多落在一个分组里：uk 落在 collection_id 上（不是 (group_id, collection_id)），
-- 否则同一个合集能同时进两个分组，界面上会出现两份。
CREATE TABLE IF NOT EXISTS `collection_group_item_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `group_id` bigint unsigned NOT NULL DEFAULT '0',
  `collection_id` bigint unsigned NOT NULL,
  `sort_order` bigint NOT NULL DEFAULT '0',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_collection_group_item_collection` (`collection_id`),
  KEY `idx_collection_group_item_group` (`group_id`,`sort_order`),
  CONSTRAINT `fk_collection_group_item_collection` FOREIGN KEY (`collection_id`) REFERENCES `collection_models` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `project_group_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `title` varchar(128) NOT NULL,
  `sort_order` bigint NOT NULL DEFAULT '0',
  PRIMARY KEY (`id`),
  KEY `idx_project_group_models_sort` (`sort_order`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `project_group_item_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `group_id` bigint unsigned NOT NULL DEFAULT '0',
  `project_id` bigint unsigned NOT NULL,
  `sort_order` bigint NOT NULL DEFAULT '0',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_project_group_item_project` (`project_id`),
  KEY `idx_project_group_item_group` (`group_id`,`sort_order`),
  CONSTRAINT `fk_project_group_item_project` FOREIGN KEY (`project_id`) REFERENCES `project_models` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `comment_digg_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `comment_id` bigint unsigned DEFAULT NULL,
  `user_id` bigint unsigned DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_comment_digg` (`comment_id`,`user_id`),
  KEY `fk_comment_digg_models_user_model` (`user_id`),
  CONSTRAINT `fk_comment_digg_models_comment_model` FOREIGN KEY (`comment_id`) REFERENCES `comment_models` (`id`),
  CONSTRAINT `fk_comment_digg_models_user_model` FOREIGN KEY (`user_id`) REFERENCES `user_models` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `comment_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `content` text NOT NULL,
  `user_id` bigint unsigned DEFAULT NULL,
  `user_nickname` varchar(64) DEFAULT NULL,
  `user_avatar` varchar(256) DEFAULT NULL,
  `article_id` bigint unsigned NOT NULL,
  `reply_id` bigint unsigned DEFAULT '0',
  `reply_user_id` bigint unsigned DEFAULT '0',
  `reply_user_nickname` varchar(64) DEFAULT NULL,
  `root_id` bigint unsigned DEFAULT '0',
  `digg_count` bigint DEFAULT '0',
  `reply_count` bigint DEFAULT '0',
  `status` tinyint DEFAULT '0',
  PRIMARY KEY (`id`),
  KEY `idx_article_root` (`article_id`,`root_id`),
  KEY `idx_comment_article_root_del_status_created` (`article_id`,`root_id`,`deleted_at`,`status`,`created_at`,`id`),
  KEY `fk_comment_models_user_model` (`user_id`),
  KEY `fk_comment_models_parent_model` (`reply_id`),
  CONSTRAINT `fk_comment_models_article_model` FOREIGN KEY (`article_id`) REFERENCES `article_models` (`id`),
  CONSTRAINT `fk_comment_models_parent_model` FOREIGN KEY (`reply_id`) REFERENCES `comment_models` (`id`),
  CONSTRAINT `fk_comment_models_user_model` FOREIGN KEY (`user_id`) REFERENCES `user_models` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `favorite_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `user_id` bigint unsigned DEFAULT NULL,
  `title` varchar(32) DEFAULT NULL,
  `cover` varchar(256) DEFAULT NULL,
  `abstract` varchar(256) DEFAULT NULL,
  `is_default` tinyint(1) DEFAULT '0',
  `article_count` bigint DEFAULT '0',
  `owner_nickname` varchar(64) DEFAULT NULL,
  `owner_avatar` varchar(256) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_favorite_user_title` (`user_id`,`title`),
  KEY `idx_favorite_models_user_id` (`user_id`),
  CONSTRAINT `fk_favorite_models_user_model` FOREIGN KEY (`user_id`) REFERENCES `user_models` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `global_notif_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `user_visible_rule` tinyint DEFAULT NULL,
  `expire_time` datetime(3) DEFAULT NULL,
  `action_user` bigint unsigned DEFAULT NULL,
  `title` varchar(64) DEFAULT NULL,
  `icon` varchar(64) DEFAULT NULL,
  `content` varchar(128) DEFAULT NULL,
  `href` varchar(256) DEFAULT NULL,
  PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `image_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `user_id` bigint unsigned DEFAULT NULL,
  `provider` varchar(16) DEFAULT 'qiniu',
  `bucket` varchar(64) DEFAULT NULL,
  `object_key` varchar(255) DEFAULT NULL,
  `file_name` varchar(255) DEFAULT NULL,
  `url` varchar(512) DEFAULT NULL,
  `mime_type` varchar(128) DEFAULT NULL,
  `size` bigint DEFAULT '0',
  `width` bigint DEFAULT '0',
  `height` bigint DEFAULT '0',
  `hash` varchar(64) DEFAULT NULL,
  `status` bigint unsigned DEFAULT '1',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_image_object_key` (`object_key`),
  UNIQUE KEY `uk_image_hash` (`hash`),
  KEY `idx_image_models_user_id` (`user_id`),
  KEY `idx_image_status_del_created` (`status`,`deleted_at`,`created_at` DESC),
  KEY `idx_image_models_url` (`url`(255))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `image_ref_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `image_id` bigint unsigned NOT NULL,
  `ref_type` bigint unsigned NOT NULL,
  `owner_id` bigint unsigned DEFAULT NULL,
  `field` bigint unsigned NOT NULL,
  `position` bigint DEFAULT '0',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_image_ref_owner_field_pos` (`ref_type`,`owner_id`,`field`,`position`,`image_id`),
  KEY `idx_image_ref_models_image_id` (`image_id`),
  KEY `idx_image_ref_models_ref_type` (`ref_type`),
  KEY `idx_image_ref_models_owner_id` (`owner_id`),
  KEY `idx_image_ref_models_field` (`field`),
  CONSTRAINT `fk_image_ref_models_image_model` FOREIGN KEY (`image_id`) REFERENCES `image_models` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `outbox_event_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `event_name` varchar(64) NOT NULL,
  `aggregate_type` varchar(64) NOT NULL,
  `aggregate_id` bigint unsigned NOT NULL,
  `payload` longtext,
  `status` varchar(16) NOT NULL,
  `attempts` bigint NOT NULL DEFAULT '0',
  `available_at` datetime(3) NOT NULL,
  `last_error` varchar(512) DEFAULT NULL,
  `dispatched_at` datetime(3) DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_outbox_event_models_event_name` (`event_name`),
  KEY `idx_outbox_event_models_aggregate_id` (`aggregate_id`),
  KEY `idx_outbox_event_models_status` (`status`),
  KEY `idx_outbox_event_models_available_at` (`available_at`),
  KEY `idx_outbox_status_available_id` (`status`,`available_at`,`id`),
  KEY `idx_outbox_status_updated_id` (`status`,`updated_at`,`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- 项目（与合集并列的独立内容实体）主表。
--
-- 结构镜像 collection_models（标题/描述/封面/展示开关/排序/创建者 + 软删），
-- 但**不共用数据**：项目是另一套表、另一套后台维护页。既有表不加列（零 DDL）。
-- 项目不进搜索索引、不接 CDC 监听——与合集同一口径：运营编排不是可检索内容。
CREATE TABLE IF NOT EXISTS `project_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `title` varchar(128) NOT NULL,
  `description` varchar(512) NOT NULL,
  `cover` longtext NOT NULL,
  `is_display` tinyint(1) NOT NULL DEFAULT '1',
  `sort_order` bigint NOT NULL DEFAULT '0',
  `creator_id` bigint unsigned NOT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_project_models_is_display` (`is_display`),
  KEY `idx_project_models_creator_id` (`creator_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- 站点运行时配置：一段一行。
-- name 取值固定为 site / ai / mail / storage / oauth / log / upload。
-- 之所以不拆成"一段一列"或"一个设置一列"：本目录的 DDL 只做
-- CREATE TABLE IF NOT EXISTS，生产上没有任何 ALTER 通道，
-- 列化会让每加一个配置字段都变成一次表结构变更。
CREATE TABLE IF NOT EXISTS `runtime_config_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `name` varchar(32) NOT NULL,
  `payload` longtext NOT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_runtime_config_models_name` (`name`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- 首页右栏卡片配置：一张卡一行。
--
-- 读侧只取 enabled = 1 的行、按 sort_order 升序；管理侧整表替换。
-- 零列变更口径下，卡片参数（如"显示几条"）以后必须走新表，
-- 不能给这里加列。
CREATE TABLE IF NOT EXISTS `sidebar_card_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `kind` varchar(32) DEFAULT NULL,
  `title` varchar(64) DEFAULT NULL,
  `sort_order` bigint DEFAULT '0',
  `enabled` tinyint(1) DEFAULT '0',
  PRIMARY KEY (`id`),
  KEY `idx_sidebar_card_models_sort_order` (`sort_order`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- 右栏富文本卡的正文：一张卡最多一行。
--
-- 与 sidebar_card_models 拆表而不是给它加列：零 DDL 的口径是"零列变更 +
-- 允许新增表"（零 DDL 硬约束，见 docs/architecture/overview.md §六 A1），正文是 longtext，塞进卡片表会让那张窄行变宽，
-- 也会让"配置快照整表替换"的语义变成两截。两张表总是一起替换，不存在
-- 正文挂在已删卡片上的窗口。
CREATE TABLE IF NOT EXISTS `sidebar_card_body_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `card_id` bigint unsigned DEFAULT NULL,
  `body` longtext,
  PRIMARY KEY (`id`),
  KEY `idx_sidebar_card_body_models_card_id` (`card_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `tag_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `title` varchar(64) DEFAULT NULL,
  `sort` bigint DEFAULT '0',
  `description` varchar(255) DEFAULT NULL,
  `article_count` bigint DEFAULT '0',
  `is_enabled` tinyint(1) DEFAULT '1',
  `created_by` bigint unsigned DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `idx_tag_models_title` (`title`),
  KEY `idx_tag_models_is_enabled` (`is_enabled`),
  KEY `idx_tag_models_created_by` (`created_by`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `user_article_favor_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `article_id` bigint unsigned DEFAULT NULL,
  `user_id` bigint unsigned DEFAULT NULL,
  `favor_id` bigint unsigned DEFAULT NULL,
  `article_title` varchar(256) DEFAULT NULL,
  `article_abstract` varchar(256) DEFAULT NULL,
  `article_cover` varchar(256) DEFAULT NULL,
  `article_status` tinyint DEFAULT '0',
  `article_author_id` bigint unsigned DEFAULT NULL,
  `article_author_nickname` varchar(64) DEFAULT NULL,
  `article_author_avatar` varchar(256) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_user_article_favor` (`article_id`,`user_id`,`favor_id`),
  KEY `idx_article_user` (`article_id`,`user_id`,`favor_id`),
  KEY `idx_user_article_favor_models_article_author_id` (`article_author_id`),
  KEY `fk_user_article_favor_models_user_model` (`user_id`),
  KEY `fk_favorite_models_article_list` (`favor_id`),
  KEY `idx_favor_folder_del_created` (`favor_id`,`deleted_at`,`created_at` DESC,`id` DESC),
  CONSTRAINT `fk_favorite_models_article_list` FOREIGN KEY (`favor_id`) REFERENCES `favorite_models` (`id`),
  CONSTRAINT `fk_user_article_favor_models_article_model` FOREIGN KEY (`article_id`) REFERENCES `article_models` (`id`),
  CONSTRAINT `fk_user_article_favor_models_user_model` FOREIGN KEY (`user_id`) REFERENCES `user_models` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `user_article_view_history_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `article_id` bigint unsigned DEFAULT NULL,
  `user_id` bigint unsigned DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_user_article_history` (`article_id`,`user_id`),
  KEY `fk_user_article_view_history_models_user_model` (`user_id`),
  KEY `idx_history_user_del_updated` (`user_id`,`deleted_at`,`updated_at` DESC,`id` DESC),
  CONSTRAINT `fk_user_article_view_history_models_article_model` FOREIGN KEY (`article_id`) REFERENCES `article_models` (`id`),
  CONSTRAINT `fk_user_article_view_history_models_user_model` FOREIGN KEY (`user_id`) REFERENCES `user_models` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `user_conf_models` (
  `user_id` bigint unsigned NOT NULL,
  `like_tags` longtext,
  `updated_username_date` datetime(3) DEFAULT NULL,
  `favorites_visibility` tinyint(1) DEFAULT NULL,
  `follow_visibility` tinyint(1) DEFAULT NULL,
  `fans_visibility` tinyint(1) DEFAULT NULL,
  `home_style_id` bigint unsigned DEFAULT NULL,
  `digg_notice_enabled` tinyint(1) DEFAULT NULL,
  `comment_notice_enabled` tinyint(1) DEFAULT NULL,
  `favor_notice_enabled` tinyint(1) DEFAULT NULL,
  `private_chat_notice_enabled` tinyint(1) DEFAULT NULL,
  `stranger_chat_enabled` tinyint(1) DEFAULT NULL,
  PRIMARY KEY (`user_id`),
  CONSTRAINT `fk_user_models_user_conf_model` FOREIGN KEY (`user_id`) REFERENCES `user_models` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `user_follow_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `followed_user_id` bigint unsigned DEFAULT NULL,
  `followed_nickname` varchar(64) DEFAULT NULL,
  `followed_avatar` varchar(256) DEFAULT NULL,
  `followed_abstract` varchar(256) DEFAULT NULL,
  `fans_user_id` bigint unsigned DEFAULT NULL,
  `fans_nickname` varchar(64) DEFAULT NULL,
  `fans_avatar` varchar(256) DEFAULT NULL,
  `fans_abstract` varchar(256) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_user_follow` (`followed_user_id`,`fans_user_id`),
  KEY `fk_user_follow_models_fans_user_model` (`fans_user_id`),
  CONSTRAINT `fk_user_follow_models_fans_user_model` FOREIGN KEY (`fans_user_id`) REFERENCES `user_models` (`id`),
  CONSTRAINT `fk_user_follow_models_followed_user_model` FOREIGN KEY (`followed_user_id`) REFERENCES `user_models` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `user_global_notif_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `msg_id` bigint unsigned DEFAULT NULL,
  `user_id` bigint unsigned DEFAULT NULL,
  `is_read` tinyint(1) DEFAULT NULL,
  `read_at` datetime(3) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_user_global_notif` (`msg_id`,`user_id`),
  KEY `idx_user_global_notif_user` (`user_id`,`msg_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `user_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `username` varchar(32) DEFAULT NULL,
  `nickname` varchar(32) DEFAULT NULL,
  `avatar` varchar(256) DEFAULT NULL,
  `abstract` varchar(256) DEFAULT NULL,
  `register_source` tinyint DEFAULT NULL,
  `password` varchar(64) DEFAULT NULL,
  `email` varchar(256) DEFAULT NULL,
  `open_id` varchar(64) DEFAULT NULL,
  `phone` varchar(20) DEFAULT NULL,
  `status` tinyint DEFAULT '1',
  `token_version` int unsigned DEFAULT '1',
  `last_password_changed_at` datetime(3) DEFAULT NULL,
  `mute_until` datetime(3) DEFAULT NULL,
  `role` tinyint DEFAULT '0',
  `ip` varchar(64) DEFAULT NULL,
  `addr` varchar(256) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_user_username` (`username`),
  UNIQUE KEY `uk_user_email` (`email`),
  UNIQUE KEY `uk_user_open_id` (`open_id`),
  UNIQUE KEY `uk_user_phone` (`phone`),
  KEY `idx_user_models_status` (`status`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `user_session_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `user_id` bigint unsigned NOT NULL,
  `refresh_token_hash` varchar(64) DEFAULT NULL,
  `ip` varchar(64) DEFAULT NULL,
  `addr` varchar(256) DEFAULT NULL,
  `ua` varchar(512) DEFAULT NULL,
  `last_seen_at` datetime(3) DEFAULT NULL,
  `expires_at` datetime(3) DEFAULT NULL,
  `revoked_at` datetime(3) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_user_session_refresh_token` (`refresh_token_hash`),
  KEY `idx_user_session_user_id` (`user_id`),
  KEY `idx_user_session_expires_at` (`expires_at`),
  KEY `idx_user_session_revoked_at` (`revoked_at`),
  CONSTRAINT `fk_user_session_models_user_model` FOREIGN KEY (`user_id`) REFERENCES `user_models` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `user_stat_models` (
  `user_id` bigint unsigned NOT NULL,
  `view_count` bigint DEFAULT '0',
  `fans_count` bigint DEFAULT '0',
  `follow_count` bigint DEFAULT '0',
  `article_visited_count` bigint DEFAULT '0',
  `article_count` bigint DEFAULT '0',
  PRIMARY KEY (`user_id`),
  CONSTRAINT `fk_user_models_user_stat_model` FOREIGN KEY (`user_id`) REFERENCES `user_models` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `user_top_article_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `user_id` bigint unsigned DEFAULT NULL,
  `article_id` bigint unsigned DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_user_top_article` (`user_id`,`article_id`),
  KEY `fk_user_top_article_models_article_model` (`article_id`),
  CONSTRAINT `fk_user_top_article_models_article_model` FOREIGN KEY (`article_id`) REFERENCES `article_models` (`id`),
  CONSTRAINT `fk_user_top_article_models_user_model` FOREIGN KEY (`user_id`) REFERENCES `user_models` (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `user_violation_appeals` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `event_id` bigint unsigned NOT NULL,
  `user_id` bigint unsigned NOT NULL,
  `reason` varchar(512) NOT NULL DEFAULT '',
  `status` varchar(16) NOT NULL DEFAULT 'pending',
  `handled_by` bigint unsigned NOT NULL DEFAULT '0',
  `handled_at` datetime(3) DEFAULT NULL,
  `note` varchar(512) NOT NULL DEFAULT '',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_user_violation_appeal_event` (`event_id`),
  KEY `idx_user_violation_appeal_status_created` (`status`,`created_at`),
  KEY `idx_user_violation_appeal_user` (`user_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `user_violation_events` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `user_id` bigint unsigned NOT NULL,
  `level` varchar(16) NOT NULL DEFAULT '',
  `score` bigint NOT NULL DEFAULT '0',
  `source` varchar(16) NOT NULL DEFAULT 'machine',
  `ref_type` varchar(32) NOT NULL DEFAULT '',
  `ref_id` bigint unsigned NOT NULL DEFAULT '0',
  `evidence` varchar(512) NOT NULL DEFAULT '',
  `status` varchar(16) NOT NULL DEFAULT 'active',
  `revoked_by` bigint unsigned NOT NULL DEFAULT '0',
  `revoked_at` datetime(3) DEFAULT NULL,
  `revoke_note` varchar(512) NOT NULL DEFAULT '',
  `ip` varchar(64) NOT NULL DEFAULT '',
  `device` varchar(128) NOT NULL DEFAULT '',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_user_violation_ref` (`ref_type`,`ref_id`,`user_id`),
  KEY `idx_user_violation_user_created` (`user_id`,`created_at`),
  KEY `idx_user_violation_status_created` (`status`,`created_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS `user_view_daily_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `user_id` bigint unsigned DEFAULT NULL,
  `viewer_user_id` bigint unsigned DEFAULT NULL,
  `view_date` date DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_user_view_daily` (`user_id`,`viewer_user_id`,`view_date`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- 文章合规风险记录（ADR-0024 / 票 312）。
-- 一篇文章一行、随提交覆盖、不存历史；文章表与审核任务表都不加列（零 DDL）。
-- 唯一允许新增表的通道：由 ADR 指名 + schema.sql 与 testkit 两处登记。
CREATE TABLE IF NOT EXISTS `article_risk_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `article_id` bigint unsigned NOT NULL,
  `verdict` varchar(16) NOT NULL DEFAULT 'clean',
  `risk_level` tinyint unsigned NOT NULL DEFAULT 0,
  `categories_json` text,
  `reasons_json` text,
  `prompt_version` varchar(64) DEFAULT NULL,
  `model_name` varchar(128) DEFAULT NULL,
  `checked_at` datetime(3) DEFAULT NULL,
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_article_risk_article` (`article_id`),
  KEY `idx_article_risk_verdict` (`verdict`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- 关键词风险：内容过滤的命中记录（ADR-0032 决策 7 / 票 396）。
-- 一条命中一条记录，**不存原文**：原文在落库前就被替换掉了，这里只有命中词、
-- 档位、类目与 ±20 字上下文片段。状态与处置痕迹列给 #398 的处置动作预留。
-- 索引按风险页的两种读法：筛选 + 分页（面 + 状态 + 时间）与按用户聚合（Top 榜）。
CREATE TABLE IF NOT EXISTS `content_filter_hit_models` (
  `id` bigint unsigned NOT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  `updated_at` datetime(3) DEFAULT NULL,
  `deleted_at` datetime(3) DEFAULT NULL,
  `surface` varchar(16) NOT NULL,
  `content_id` bigint unsigned NOT NULL,
  `user_id` bigint unsigned NOT NULL,
  `hits_json` text NOT NULL,
  `hit_count` bigint NOT NULL DEFAULT '0',
  `status` varchar(16) NOT NULL DEFAULT 'pending',
  `handler_id` bigint unsigned NOT NULL DEFAULT '0',
  `handled_at` datetime(3) DEFAULT NULL,
  `note` varchar(512) NOT NULL DEFAULT '',
  PRIMARY KEY (`id`),
  KEY `idx_content_filter_hit_surface_status_created` (`surface`,`status`,`created_at`),
  KEY `idx_content_filter_hit_user` (`user_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;



