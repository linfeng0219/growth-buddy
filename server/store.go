package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
)

type LevelSpec struct {
	XP   int    `json:"xp"`
	Name string `json:"name"`
	Talk string `json:"talk"`
}

var Levels = []LevelSpec{
	{XP: 0, Name: "一颗蛋", Talk: "抱抱我，完成一件小事我就会慢慢破壳哦。"},
	{XP: 10, Name: "破壳啦", Talk: "哇，外面的世界好暖和！快带我去看看吧。"},
	{XP: 30, Name: "幼年体", Talk: "我已经长出小耳朵啦！今天你完成了什么呀？"},
	{XP: 60, Name: "少年体", Talk: "听说图鉴里有好多好朋友，带一位出来陪我玩吧！"},
	{XP: 120, Name: "成年体", Talk: "你好呀老朋友！神秘蛋也解锁啦，一起去看看惊喜吧。"},
	{XP: 200, Name: "守护兽", Talk: "守护兽达成！我们一起记录每一天的成长闪光吧！"},
}

type DefaultTaskSpec struct {
	Emoji string
	Label string
	Pts   int
}

var DefaultTasks = []DefaultTaskSpec{
	{Emoji: "📚", Label: "完成学习块", Pts: 3},
	{Emoji: "📖", Label: "阅读 20 分钟", Pts: 5},
	{Emoji: "🌳", Label: "户外 1 小时", Pts: 5},
	{Emoji: "🌙", Label: "按时上床", Pts: 3},
	{Emoji: "🎒", Label: "自己整理书包", Pts: 2},
	{Emoji: "🌟", Label: "额外好表现（家长自定）", Pts: 5},
}

type Species struct {
	ID            string  `json:"id"`
	FamilyID      string  `json:"family_id,omitempty"`
	Name          string  `json:"name"`
	Color         string  `json:"color"`
	Ear           string  `json:"ear"`
	Acc           string  `json:"acc"`
	Tail          string  `json:"tail"`
	Mouth         string  `json:"mouth"`
	Base          string  `json:"base"`
	Ahoge         int     `json:"ahoge"`
	Hint          string  `json:"hint"`
	TargetChildID *string `json:"target_child_id,omitempty"`
	AddedAt       int64   `json:"added_at"`
}

var BuiltinSpecies = []Species{
	{ID: "b0", Name: "小元气", Color: "#ed8e32", Ear: "pointy", Acc: "crown", Tail: "wing", Mouth: "cat", Base: "grass", Ahoge: 1, Hint: "经典元气守护宠", AddedAt: 0},
	{ID: "b1", Name: "小团子", Color: "#ec9844", Ear: "round", Acc: "none", Tail: "puff", Mouth: "smile", Base: "grass", Ahoge: 1, Hint: "最初的伙伴", AddedAt: 0},
	{ID: "b2", Name: "雪球", Color: "#f2eee4", Ear: "tall", Acc: "scarf", Tail: "puff", Mouth: "buck", Base: "snow", Ahoge: 0, Hint: "冬天上线", AddedAt: 0},
	{ID: "b3", Name: "桔子", Color: "#ec9139", Ear: "pointy", Acc: "none", Tail: "fox", Mouth: "cat", Base: "grass", Ahoge: 0, Hint: "机灵鬼", AddedAt: 0},
	{ID: "b4", Name: "墨墨", Color: "#7f818f", Ear: "pointy", Acc: "star", Tail: "fox", Mouth: "smile", Base: "cloud", Ahoge: 0, Hint: "夜行侠", AddedAt: 0},
	{ID: "b5", Name: "果果", Color: "#6ea854", Ear: "horn", Acc: "none", Tail: "dragon", Mouth: "smile", Base: "grass", Ahoge: 0, Hint: "史前来客", AddedAt: 0},
	{ID: "b6", Name: "汤圆", Color: "#4c5261", Ear: "none", Acc: "bow", Tail: "puff", Mouth: "smile", Base: "snow", Ahoge: 0, Hint: "南极选民", AddedAt: 0},
	{ID: "b7", Name: "糖糖", Color: "#f2a8bc", Ear: "unicorn", Acc: "star", Tail: "wing", Mouth: "smile", Base: "cloud", Ahoge: 0, Hint: "梦幻限定", AddedAt: 0},
	{ID: "b8", Name: "焰焰", Color: "#d96338", Ear: "horn", Acc: "crown", Tail: "wing", Mouth: "fang", Base: "sand", Ahoge: 0, Hint: "传说守护", AddedAt: 0},
	{ID: "b9", Name: "暖宝", Color: "#f3c15a", Ear: "floppy", Acc: "scarf", Tail: "fox", Mouth: "cat", Base: "cloud", Ahoge: 1, Hint: "暖洋洋的陪伴", AddedAt: 0},
}

func LevelForXP(xp int) int {
	lv := 0
	for i, l := range Levels {
		if xp >= l.XP {
			lv = i
		}
	}
	return lv
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

func nowMs() int64 {
	return time.Now().UnixMilli()
}

func clampInt(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func normalizeChildUsername(raw string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(raw))
	if clean == "" {
		return "", nil
	}
	rLen := len([]rune(clean))
	if rLen < 3 || rLen > 32 {
		return "", errors.New("孩子登录账号需为 3~32 个字符")
	}
	for _, ch := range clean {
		if unicode.IsSpace(ch) {
			return "", errors.New("孩子登录账号不能包含空格")
		}
	}
	return clean, nil
}

type Store struct {
	db            *SQLiteDB
	releasesDir   string
	presenceMu    sync.Mutex
	presenceTouch map[string]int64
}

func NewStore(dbPath, releasesDir string) (*Store, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, err
		}
	}
	if releasesDir != "" {
		if err := os.MkdirAll(releasesDir, 0o755); err != nil {
			return nil, err
		}
	}
	db, err := OpenSQLite(dbPath)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, releasesDir: releasesDir}
	if err := s.initSchema(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) initSchema() error {
	ddl := `
		PRAGMA journal_mode = WAL;
		PRAGMA foreign_keys = ON;

		CREATE TABLE IF NOT EXISTS admins (
			id TEXT PRIMARY KEY,
			username TEXT NOT NULL UNIQUE,
			display_name TEXT NOT NULL,
			password_hash TEXT NOT NULL,
			created_at INTEGER NOT NULL
		);

		CREATE TABLE IF NOT EXISTS families (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			family_code TEXT NOT NULL UNIQUE,
			created_at INTEGER NOT NULL
		);

		CREATE TABLE IF NOT EXISTS parents (
			id TEXT PRIMARY KEY,
			family_id TEXT NOT NULL REFERENCES families(id) ON DELETE CASCADE,
			username TEXT NOT NULL UNIQUE,
			display_name TEXT NOT NULL,
			password_hash TEXT NOT NULL,
			password_plain TEXT NOT NULL DEFAULT '',
			health_role TEXT NOT NULL DEFAULT 'editor',
			is_owner INTEGER NOT NULL DEFAULT 0,
			can_manage_tasks INTEGER NOT NULL DEFAULT 1,
			can_manage_family INTEGER NOT NULL DEFAULT 1,
			created_at INTEGER NOT NULL
		);

		CREATE TABLE IF NOT EXISTS children (
			id TEXT PRIMARY KEY,
			family_id TEXT NOT NULL REFERENCES families(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			avatar_idx INTEGER NOT NULL DEFAULT 0,
			username TEXT NOT NULL DEFAULT '',
			password_hash TEXT NOT NULL DEFAULT '',
			password_plain TEXT NOT NULL DEFAULT '',
			pin TEXT NOT NULL DEFAULT '',
			xp INTEGER NOT NULL DEFAULT 0,
			coupons INTEGER NOT NULL DEFAULT 0,
			muted INTEGER NOT NULL DEFAULT 0,
			age INTEGER NOT NULL DEFAULT 7,
			quiz_difficulty TEXT NOT NULL DEFAULT 'normal',
			health_metrics TEXT NOT NULL DEFAULT '',
			max_owned_groups INTEGER NOT NULL DEFAULT 3,
			adventure_win_date TEXT NOT NULL DEFAULT '',
			adventure_win_xp INTEGER NOT NULL DEFAULT 0,
			adventure_win_counts TEXT NOT NULL DEFAULT '{}',
			created_at INTEGER NOT NULL
		);

		CREATE TABLE IF NOT EXISTS child_pets (
			id TEXT PRIMARY KEY,
			child_id TEXT NOT NULL REFERENCES children(id) ON DELETE CASCADE,
			species_id TEXT NOT NULL DEFAULT 'b1',
			pet_name TEXT NOT NULL DEFAULT '',
			is_custom_name INTEGER NOT NULL DEFAULT 0,
			is_active INTEGER NOT NULL DEFAULT 0,
			pet_health TEXT NOT NULL DEFAULT 'normal',
			heal_progress INTEGER NOT NULL DEFAULT 0,
			last_health_date TEXT NOT NULL DEFAULT '',
			xp INTEGER NOT NULL DEFAULT 0,
			adopted_date TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_child_pets_child ON child_pets(child_id, is_active DESC, created_at ASC);

		CREATE TABLE IF NOT EXISTS tasks (
			id TEXT PRIMARY KEY,
			family_id TEXT NOT NULL REFERENCES families(id) ON DELETE CASCADE,
			emoji TEXT NOT NULL DEFAULT '✨',
			icon_url TEXT NOT NULL DEFAULT '',
			label TEXT NOT NULL,
			pts INTEGER NOT NULL DEFAULT 3,
			scope TEXT NOT NULL DEFAULT 'all',
			task_type TEXT NOT NULL DEFAULT 'normal',
			duration_sec INTEGER NOT NULL DEFAULT 60,
			target_count INTEGER NOT NULL DEFAULT 60,
			min_difficulty TEXT NOT NULL DEFAULT 'any',
			timer_mode TEXT NOT NULL DEFAULT 'none',
			require_photo INTEGER NOT NULL DEFAULT 0,
			max_photos INTEGER NOT NULL DEFAULT 1,
			repeat_mode TEXT NOT NULL DEFAULT 'daily',
			repeat_days TEXT NOT NULL DEFAULT '1,2,3,4,5,6,7',
			due_date TEXT NOT NULL DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 1,
			sort_order INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL
		);

		CREATE TABLE IF NOT EXISTS task_assignments (
			task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
			child_id TEXT NOT NULL REFERENCES children(id) ON DELETE CASCADE,
			PRIMARY KEY (task_id, child_id)
		);

		CREATE TABLE IF NOT EXISTS checkin_logs (
			id TEXT PRIMARY KEY,
			family_id TEXT NOT NULL REFERENCES families(id) ON DELETE CASCADE,
			child_id TEXT NOT NULL REFERENCES children(id) ON DELETE CASCADE,
			task_id TEXT NOT NULL,
			task_label TEXT NOT NULL,
			pts INTEGER NOT NULL,
			actual_count INTEGER,
			actual_duration INTEGER,
			log_type TEXT NOT NULL DEFAULT 'checkin',
			checkin_date TEXT NOT NULL,
			created_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_checkin_child_task_date ON checkin_logs(child_id, task_id, checkin_date);

		CREATE TABLE IF NOT EXISTS custom_species (
			id TEXT PRIMARY KEY,
			family_id TEXT NOT NULL REFERENCES families(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			color TEXT NOT NULL,
			ear TEXT NOT NULL,
			acc TEXT NOT NULL,
			tail TEXT NOT NULL,
			mouth TEXT NOT NULL,
			base TEXT NOT NULL,
			hint TEXT NOT NULL DEFAULT '',
			target_child_id TEXT REFERENCES children(id) ON DELETE SET NULL,
			added_at INTEGER NOT NULL
		);

		CREATE TABLE IF NOT EXISTS polaroids (
			id TEXT PRIMARY KEY,
			family_id TEXT NOT NULL REFERENCES families(id) ON DELETE CASCADE,
			child_id TEXT NOT NULL REFERENCES children(id) ON DELETE CASCADE,
			avatar_idx INTEGER NOT NULL DEFAULT 0,
			pet_ref TEXT NOT NULL,
			pet_lv INTEGER NOT NULL DEFAULT 0,
			photo_date TEXT NOT NULL,
			note TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			UNIQUE(child_id, photo_date)
		);

		CREATE TABLE IF NOT EXISTS egg_grants (
			id TEXT PRIMARY KEY,
			family_id TEXT NOT NULL REFERENCES families(id) ON DELETE CASCADE,
			child_id TEXT NOT NULL REFERENCES children(id) ON DELETE CASCADE,
			parent_id TEXT NOT NULL REFERENCES parents(id) ON DELETE CASCADE,
			amount INTEGER NOT NULL DEFAULT 1,
			reason TEXT NOT NULL DEFAULT '25积分兑换确认',
			created_at INTEGER NOT NULL
		);

		CREATE TABLE IF NOT EXISTS app_releases (
			id TEXT PRIMARY KEY,
			platform TEXT NOT NULL DEFAULT 'android',
			version_code INTEGER NOT NULL,
			version_name TEXT NOT NULL,
			release_notes TEXT NOT NULL DEFAULT '',
			force_update INTEGER NOT NULL DEFAULT 0,
			file_name TEXT NOT NULL DEFAULT '',
			file_size INTEGER NOT NULL DEFAULT 0,
			sha256 TEXT NOT NULL DEFAULT '',
			download_url TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL
		);

		CREATE TABLE IF NOT EXISTS family_task_icons (
			id TEXT PRIMARY KEY,
			family_id TEXT NOT NULL REFERENCES families(id) ON DELETE CASCADE,
			category TEXT NOT NULL DEFAULT '自定义',
			label TEXT NOT NULL,
			image_data TEXT NOT NULL,
			created_at INTEGER NOT NULL
		);

		CREATE TABLE IF NOT EXISTS family_letters (
			id TEXT PRIMARY KEY,
			family_id TEXT NOT NULL REFERENCES families(id) ON DELETE CASCADE,
			child_id TEXT NOT NULL REFERENCES children(id) ON DELETE CASCADE,
			sender_role TEXT NOT NULL,
			sender_name TEXT NOT NULL,
			stamp TEXT NOT NULL DEFAULT '💌',
			title TEXT NOT NULL DEFAULT '',
			content TEXT NOT NULL,
			bonus_xp INTEGER NOT NULL DEFAULT 0,
			is_read INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_family_letters_child ON family_letters(child_id, created_at DESC);

		CREATE TABLE IF NOT EXISTS friend_requests (
			id TEXT PRIMARY KEY,
			from_child_id TEXT NOT NULL REFERENCES children(id) ON DELETE CASCADE,
			to_child_id TEXT NOT NULL REFERENCES children(id) ON DELETE CASCADE,
			message TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'pending',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_friend_req_to ON friend_requests(to_child_id, status, created_at DESC);
		CREATE INDEX IF NOT EXISTS idx_friend_req_from ON friend_requests(from_child_id, status);

		CREATE TABLE IF NOT EXISTS friendships (
			child_id TEXT NOT NULL REFERENCES children(id) ON DELETE CASCADE,
			friend_child_id TEXT NOT NULL REFERENCES children(id) ON DELETE CASCADE,
			group_name TEXT NOT NULL DEFAULT '朋友',
			created_at INTEGER NOT NULL,
			PRIMARY KEY (child_id, friend_child_id)
		);
		CREATE INDEX IF NOT EXISTS idx_friendships_child ON friendships(child_id, group_name);

		CREATE TABLE IF NOT EXISTS parent_friend_requests (
			id TEXT PRIMARY KEY,
			from_parent_id TEXT NOT NULL REFERENCES parents(id) ON DELETE CASCADE,
			to_parent_id TEXT NOT NULL REFERENCES parents(id) ON DELETE CASCADE,
			message TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'pending',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_pfreq_to ON parent_friend_requests(to_parent_id, status, created_at DESC);
		CREATE INDEX IF NOT EXISTS idx_pfreq_from ON parent_friend_requests(from_parent_id, status);

		CREATE TABLE IF NOT EXISTS parent_friendships (
			parent_id TEXT NOT NULL REFERENCES parents(id) ON DELETE CASCADE,
			friend_parent_id TEXT NOT NULL REFERENCES parents(id) ON DELETE CASCADE,
			group_name TEXT NOT NULL DEFAULT '朋友',
			created_at INTEGER NOT NULL,
			PRIMARY KEY (parent_id, friend_parent_id)
		);
		CREATE INDEX IF NOT EXISTS idx_pfriends_pid ON parent_friendships(parent_id, group_name);

		CREATE TABLE IF NOT EXISTS chat_media (
			id TEXT PRIMARY KEY,
			conv_key TEXT NOT NULL,
			mime_type TEXT NOT NULL,
			data_b64 TEXT NOT NULL,
			byte_size INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_chat_media_conv ON chat_media(conv_key);

		CREATE TABLE IF NOT EXISTS chat_messages (
			id TEXT PRIMARY KEY,
			conv_key TEXT NOT NULL,
			sender_type TEXT NOT NULL,
			sender_id TEXT NOT NULL,
			receiver_type TEXT NOT NULL,
			receiver_id TEXT NOT NULL,
			msg_type TEXT NOT NULL,
			text_content TEXT NOT NULL DEFAULT '',
			media_id TEXT NOT NULL DEFAULT '',
			duration_sec INTEGER NOT NULL DEFAULT 0,
			is_read INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_chat_conv ON chat_messages(conv_key, created_at ASC);
		CREATE INDEX IF NOT EXISTS idx_chat_unread ON chat_messages(receiver_type, receiver_id, is_read);

		CREATE TABLE IF NOT EXISTS chat_groups (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			family_id TEXT NOT NULL DEFAULT '',
			is_family_default INTEGER NOT NULL DEFAULT 0,
			creator_type TEXT NOT NULL DEFAULT 'system',
			creator_id TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL
		);
		CREATE UNIQUE INDEX IF NOT EXISTS idx_chat_groups_family ON chat_groups(family_id) WHERE is_family_default = 1;

		CREATE TABLE IF NOT EXISTS chat_group_members (
			group_id TEXT NOT NULL REFERENCES chat_groups(id) ON DELETE CASCADE,
			member_type TEXT NOT NULL,
			member_id TEXT NOT NULL,
			role TEXT NOT NULL DEFAULT 'member',
			last_read_at INTEGER NOT NULL DEFAULT 0,
			joined_at INTEGER NOT NULL,
			PRIMARY KEY (group_id, member_type, member_id)
		);
		CREATE INDEX IF NOT EXISTS idx_cgm_member ON chat_group_members(member_type, member_id);

		CREATE TABLE IF NOT EXISTS custom_quiz_questions (
			id TEXT PRIMARY KEY,
			family_id TEXT NOT NULL REFERENCES families(id) ON DELETE CASCADE,
			age_group TEXT NOT NULL DEFAULT '',
			difficulty TEXT NOT NULL DEFAULT 'normal',
			category TEXT NOT NULL DEFAULT '家长定制',
			topic TEXT NOT NULL DEFAULT '',
			question TEXT NOT NULL,
			options_json TEXT NOT NULL,
			answer_idx INTEGER NOT NULL DEFAULT 0,
			explain TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_custom_quiz_family ON custom_quiz_questions(family_id, created_at DESC);

		CREATE TABLE IF NOT EXISTS pet_chat_history (
			id TEXT PRIMARY KEY,
			family_id TEXT NOT NULL REFERENCES families(id) ON DELETE CASCADE,
			child_id TEXT NOT NULL REFERENCES children(id) ON DELETE CASCADE,
			role TEXT NOT NULL,
			content TEXT NOT NULL,
			created_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_pet_chat_child ON pet_chat_history(child_id, created_at DESC);

		CREATE TABLE IF NOT EXISTS system_settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL DEFAULT '',
			updated_at INTEGER NOT NULL
		);

		CREATE TABLE IF NOT EXISTS child_timetable (
			id TEXT PRIMARY KEY,
			family_id TEXT NOT NULL REFERENCES families(id) ON DELETE CASCADE,
			child_id TEXT NOT NULL REFERENCES children(id) ON DELETE CASCADE,
			weekday INTEGER NOT NULL,
			slot_order INTEGER NOT NULL,
			time_range TEXT NOT NULL DEFAULT '',
			subject TEXT NOT NULL,
			note TEXT NOT NULL DEFAULT '',
			updated_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_timetable_child_day ON child_timetable(child_id, weekday, slot_order);

		CREATE TABLE IF NOT EXISTS checkin_challenges (
			id TEXT PRIMARY KEY,
			family_id TEXT NOT NULL REFERENCES families(id) ON DELETE CASCADE,
			task_id TEXT NOT NULL,
			task_label TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL,
			target_days INTEGER NOT NULL DEFAULT 7,
			badge_name TEXT NOT NULL,
			badge_emoji TEXT NOT NULL DEFAULT '🏅',
			badge_tier TEXT NOT NULL DEFAULT 'gold',
			bonus_xp INTEGER NOT NULL DEFAULT 0,
			bonus_coupons INTEGER NOT NULL DEFAULT 0,
			scope TEXT NOT NULL DEFAULT 'all',
			target_child_ids_json TEXT NOT NULL DEFAULT '[]',
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_challenges_family ON checkin_challenges(family_id, created_at DESC);

		CREATE TABLE IF NOT EXISTS child_challenges (
			id TEXT PRIMARY KEY,
			family_id TEXT NOT NULL REFERENCES families(id) ON DELETE CASCADE,
			challenge_id TEXT NOT NULL REFERENCES checkin_challenges(id) ON DELETE CASCADE,
			child_id TEXT NOT NULL REFERENCES children(id) ON DELETE CASCADE,
			status TEXT NOT NULL DEFAULT 'active',
			claimed_date TEXT NOT NULL,
			current_streak INTEGER NOT NULL DEFAULT 0,
			last_checkin_date TEXT NOT NULL DEFAULT '',
			completed_at INTEGER NOT NULL DEFAULT 0,
			completed_date TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			UNIQUE(challenge_id, child_id)
		);
		CREATE INDEX IF NOT EXISTS idx_child_challenges_kid ON child_challenges(child_id, status);

		CREATE TABLE IF NOT EXISTS health_records (
			id TEXT PRIMARY KEY,
			family_id TEXT NOT NULL REFERENCES families(id) ON DELETE CASCADE,
			member_type TEXT NOT NULL,
			member_id TEXT NOT NULL,
			metric_type TEXT NOT NULL,
			val1 REAL NOT NULL,
			val2 REAL,
			val3 REAL,
			unit TEXT NOT NULL DEFAULT '',
			context_tag TEXT NOT NULL DEFAULT '',
			status_tag TEXT NOT NULL DEFAULT '',
			measured_date TEXT NOT NULL,
			measured_time TEXT NOT NULL DEFAULT '08:00',
			measured_at INTEGER NOT NULL,
			note TEXT NOT NULL DEFAULT '',
			photo_data TEXT NOT NULL DEFAULT '',
			private_only INTEGER NOT NULL DEFAULT 0,
			recorded_by_type TEXT NOT NULL,
			recorded_by_id TEXT NOT NULL,
			recorded_by_name TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_health_records_fam_member_time ON health_records(family_id, member_type, member_id, measured_at DESC);

		CREATE TABLE IF NOT EXISTS pet_chat_alerts (
			id TEXT PRIMARY KEY,
			family_id TEXT NOT NULL REFERENCES families(id) ON DELETE CASCADE,
			child_id TEXT NOT NULL REFERENCES children(id) ON DELETE CASCADE,
			severity TEXT NOT NULL DEFAULT 'care',
			reason TEXT NOT NULL DEFAULT '',
			suggestion TEXT NOT NULL DEFAULT '',
			is_read INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_pet_alerts_fam_unread ON pet_chat_alerts(family_id, is_read, created_at DESC);
	`
	if err := s.db.ExecRaw(ddl); err != nil {
		return err
	}

	migrations := [][3]string{
		{"parents", "password_plain", "password_plain TEXT NOT NULL DEFAULT ''"},
		{"parents", "avatar_idx", "avatar_idx INTEGER NOT NULL DEFAULT 0"},
		{"parents", "avatar_data", "avatar_data TEXT NOT NULL DEFAULT ''"},
		{"parents", "avatar_updated_at", "avatar_updated_at INTEGER NOT NULL DEFAULT 0"},
		{"parents", "friend_code", "friend_code TEXT NOT NULL DEFAULT ''"},
		{"parents", "last_seen_at", "last_seen_at INTEGER NOT NULL DEFAULT 0"},
		{"parents", "health_role", "health_role TEXT NOT NULL DEFAULT 'editor'"},
		{"parents", "is_owner", "is_owner INTEGER NOT NULL DEFAULT 0"},
		{"parents", "can_manage_tasks", "can_manage_tasks INTEGER NOT NULL DEFAULT 1"},
		{"parents", "can_manage_family", "can_manage_family INTEGER NOT NULL DEFAULT 1"},
		{"children", "username", "username TEXT NOT NULL DEFAULT ''"},
		{"children", "password_hash", "password_hash TEXT NOT NULL DEFAULT ''"},
		{"children", "password_plain", "password_plain TEXT NOT NULL DEFAULT ''"},
		{"children", "avatar_data", "avatar_data TEXT NOT NULL DEFAULT ''"},
		{"children", "avatar_updated_at", "avatar_updated_at INTEGER NOT NULL DEFAULT 0"},
		{"children", "pet_health", "pet_health TEXT NOT NULL DEFAULT 'normal'"},
		{"children", "heal_progress", "heal_progress INTEGER NOT NULL DEFAULT 0"},
		{"children", "last_health_date", "last_health_date TEXT NOT NULL DEFAULT ''"},
		{"children", "age", "age INTEGER NOT NULL DEFAULT 7"},
		{"children", "quiz_difficulty", "quiz_difficulty TEXT NOT NULL DEFAULT 'normal'"},
		{"children", "discover_modules", "discover_modules TEXT NOT NULL DEFAULT ''"},
		{"children", "health_metrics", "health_metrics TEXT NOT NULL DEFAULT ''"},
		{"children", "max_owned_groups", "max_owned_groups INTEGER NOT NULL DEFAULT 3"},
		{"children", "adventure_win_date", "adventure_win_date TEXT NOT NULL DEFAULT ''"},
		{"children", "adventure_win_xp", "adventure_win_xp INTEGER NOT NULL DEFAULT 0"},
		{"children", "adventure_win_counts", "adventure_win_counts TEXT NOT NULL DEFAULT '{}'"},
		{"children", "friend_code", "friend_code TEXT NOT NULL DEFAULT ''"},
		{"children", "last_seen_at", "last_seen_at INTEGER NOT NULL DEFAULT 0"},
		{"children", "equipped_badge_id", "equipped_badge_id TEXT NOT NULL DEFAULT ''"},
		{"children", "pet_chat_enabled", "pet_chat_enabled INTEGER NOT NULL DEFAULT 1"},
		{"children", "pet_chat_daily_limit", "pet_chat_daily_limit INTEGER NOT NULL DEFAULT 15"},
		{"children", "pet_chat_nudge_after", "pet_chat_nudge_after INTEGER NOT NULL DEFAULT 4"},
		{"children", "pet_chat_sleep_start", "pet_chat_sleep_start TEXT NOT NULL DEFAULT '21:00'"},
		{"children", "pet_chat_count_date", "pet_chat_count_date TEXT NOT NULL DEFAULT ''"},
		{"children", "pet_chat_count_today", "pet_chat_count_today INTEGER NOT NULL DEFAULT 0"},
		{"polaroids", "avatar_data", "avatar_data TEXT NOT NULL DEFAULT ''"},
		{"polaroids", "pet_name", "pet_name TEXT NOT NULL DEFAULT ''"},
		{"polaroids", "ai_caption", "ai_caption TEXT NOT NULL DEFAULT ''"},
		{"child_pets", "is_custom_name", "is_custom_name INTEGER NOT NULL DEFAULT 0"},
		{"child_pets", "pet_health", "pet_health TEXT NOT NULL DEFAULT 'normal'"},
		{"child_pets", "heal_progress", "heal_progress INTEGER NOT NULL DEFAULT 0"},
		{"child_pets", "last_health_date", "last_health_date TEXT NOT NULL DEFAULT ''"},
		{"child_pets", "xp", "xp INTEGER NOT NULL DEFAULT 0"},
		{"tasks", "icon_url", "icon_url TEXT NOT NULL DEFAULT ''"},
		{"tasks", "task_type", "task_type TEXT NOT NULL DEFAULT 'normal'"},
		{"tasks", "duration_sec", "duration_sec INTEGER NOT NULL DEFAULT 60"},
		{"tasks", "target_count", "target_count INTEGER NOT NULL DEFAULT 60"},
		{"tasks", "min_difficulty", "min_difficulty TEXT NOT NULL DEFAULT 'any'"},
		{"tasks", "timer_mode", "timer_mode TEXT NOT NULL DEFAULT 'none'"},
		{"tasks", "require_photo", "require_photo INTEGER NOT NULL DEFAULT 0"},
		{"tasks", "max_photos", "max_photos INTEGER NOT NULL DEFAULT 1"},
		{"tasks", "repeat_mode", "repeat_mode TEXT NOT NULL DEFAULT 'daily'"},
		{"tasks", "repeat_days", "repeat_days TEXT NOT NULL DEFAULT '1,2,3,4,5,6,7'"},
		{"tasks", "due_date", "due_date TEXT NOT NULL DEFAULT ''"},
		{"checkin_logs", "actual_count", "actual_count INTEGER"},
		{"checkin_logs", "actual_duration", "actual_duration INTEGER"},
		{"checkin_logs", "photo_data", "photo_data TEXT NOT NULL DEFAULT ''"},
		{"checkin_logs", "ai_review", "ai_review TEXT NOT NULL DEFAULT ''"},
		{"checkin_logs", "log_type", "log_type TEXT NOT NULL DEFAULT 'checkin'"},
		{"checkin_challenges", "badge_tier", "badge_tier TEXT NOT NULL DEFAULT 'gold'"},
	}
	for _, m := range migrations {
		if err := s.ensureColumn(m[0], m[1], m[2]); err != nil {
			return err
		}
	}
	if err := s.migrateCheckinLogsMultiCheckin(); err != nil {
		return err
	}
	if err := s.db.ExecRaw("CREATE UNIQUE INDEX IF NOT EXISTS idx_children_username ON children(username) WHERE username != ''"); err != nil {
		return err
	}
	if err := s.db.ExecRaw("CREATE UNIQUE INDEX IF NOT EXISTS idx_children_friend_code ON children(friend_code) WHERE friend_code != ''"); err != nil {
		return err
	}
	if err := s.db.ExecRaw("CREATE UNIQUE INDEX IF NOT EXISTS idx_parents_friend_code ON parents(friend_code) WHERE friend_code != ''"); err != nil {
		return err
	}

	if err := s.db.WithLock(func(tx *Tx) error {
		var emptyIDs []string
		_ = tx.Query("SELECT id FROM children WHERE friend_code = ''", func(r SQLiteRow) error {
			emptyIDs = append(emptyIDs, r.String(0))
			return nil
		})
		for _, cid := range emptyIDs {
			code := s.uniqueFriendCodeLocked(tx)
			_, _ = tx.Exec("UPDATE children SET friend_code = ? WHERE id = ?", code, cid)
		}
		var emptyParentIDs []string
		_ = tx.Query("SELECT id FROM parents WHERE friend_code = ''", func(r SQLiteRow) error {
			emptyParentIDs = append(emptyParentIDs, r.String(0))
			return nil
		})
		for _, pid := range emptyParentIDs {
			code := s.uniqueFriendCodeLocked(tx)
			_, _ = tx.Exec("UPDATE parents SET friend_code = ? WHERE id = ?", code, pid)
		}
		var famIDs []string
		_ = tx.Query("SELECT id FROM families", func(r SQLiteRow) error {
			famIDs = append(famIDs, r.String(0))
			return nil
		})
		for _, fid := range famIDs {
			_ = s.syncFamilyGroupLocked(tx, fid)
			var ownerCnt int
			_ = tx.QueryRow("SELECT COUNT(*) FROM parents WHERE family_id = ? AND is_owner = 1", func(r SQLiteRow) error {
				ownerCnt = r.Int(0)
				return nil
			}, fid)
			if ownerCnt == 0 {
				var firstPID string
				_ = tx.QueryRow("SELECT id FROM parents WHERE family_id = ? ORDER BY created_at ASC LIMIT 1", func(r SQLiteRow) error {
					firstPID = r.String(0)
					return nil
				}, fid)
				if firstPID != "" {
					_, _ = tx.Exec("UPDATE parents SET is_owner = 1, can_manage_tasks = 1, can_manage_family = 1, health_role = 'editor' WHERE id = ?", firstPID)
				}
			}
		}
		if err := s.migrateChildPetsLocked(tx); err != nil {
			return err
		}
		if err := s.migrateChildPetXPLocked(tx); err != nil {
			return err
		}
		if err := s.migrateDiscoverModuleLocked(tx, "migrated_discover_health_v1", "health"); err != nil {
			return err
		}
		if err := s.migrateDiscoverModuleLocked(tx, "migrated_discover_dino_v1", "dino_word"); err != nil {
			return err
		}
		var count int
		_ = tx.QueryRow("SELECT COUNT(*) FROM admins", func(r SQLiteRow) error {
			count = r.Int(0)
			return nil
		})
		if count == 0 {
			initUser := strings.ToLower(strings.TrimSpace(os.Getenv("ADMIN_USERNAME")))
			if initUser == "" {
				initUser = "admin"
			}
			initPass := os.Getenv("ADMIN_PASSWORD")
			if initPass == "" {
				initPass = "admin1234"
			}
			_, err := tx.Exec(
				"INSERT INTO admins (id, username, display_name, password_hash, created_at) VALUES (?, ?, ?, ?, ?)",
				GenID("adm_"), initUser, "系统管理员", HashPassword(initPass), nowMs(),
			)
			return err
		}
		return nil
	}); err != nil {
		return err
	}
	// 如果旧表存在直接挂载在 children 上的宠物字段，在迁移至 child_pets 后安全移除
	for _, dropCol := range []string{"pet_name", "active_companion", "pet_health", "heal_progress", "last_health_date"} {
		hasCol := false
		_ = s.db.WithLock(func(tx *Tx) error {
			return tx.Query("PRAGMA table_info(children)", func(r SQLiteRow) error {
				if r.String(1) == dropCol {
					hasCol = true
				}
				return nil
			})
		})
		if hasCol {
			_ = s.db.ExecRaw("ALTER TABLE children DROP COLUMN " + dropCol)
		}
	}
	// 移除已废弃的旧过渡表 child_owned_species
	_ = s.db.ExecRaw("DROP TABLE IF EXISTS child_owned_species")
	// 每个孩子同一物种仅限领养 1 只，清理可能存在的重复行后建立唯一索引
	_ = s.db.ExecRaw("DELETE FROM child_pets WHERE rowid NOT IN (SELECT MIN(rowid) FROM child_pets GROUP BY child_id, species_id)")
	if err := s.db.ExecRaw("CREATE UNIQUE INDEX IF NOT EXISTS idx_child_pets_unique_species ON child_pets(child_id, species_id)"); err != nil {
		return err
	}
	return nil
}

func formatDefaultPetName(childName, speciesName string, dupIndex int) string {
	sp := strings.TrimSpace(speciesName)
	if sp == "" {
		sp = "小团子"
	}
	cn := strings.TrimSpace(childName)
	base := sp
	if cn != "" {
		base = cn + "的" + sp
	}
	if dupIndex > 1 {
		base = fmt.Sprintf("%s%d", base, dupIndex)
	}
	return truncateRunes(base, 16)
}

func (s *Store) speciesNameLocked(tx *Tx, familyID, speciesID string) string {
	for _, b := range BuiltinSpecies {
		if b.ID == speciesID {
			return b.Name
		}
	}
	var name string
	if familyID != "" && speciesID != "" {
		_ = tx.QueryRow("SELECT name FROM custom_species WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			name = r.String(0)
			return nil
		}, speciesID, familyID)
	}
	if strings.TrimSpace(name) == "" {
		return "小团子"
	}
	return strings.TrimSpace(name)
}

func (s *Store) migrateChildPetsLocked(tx *Tx) error {
	hasPetNameCol := false
	hasActiveCompCol := false
	hasHealthCol := false
	hasHealProgCol := false
	hasLastHealthCol := false
	_ = tx.Query("PRAGMA table_info(children)", func(r SQLiteRow) error {
		switch r.String(1) {
		case "pet_name":
			hasPetNameCol = true
		case "active_companion":
			hasActiveCompCol = true
		case "pet_health":
			hasHealthCol = true
		case "heal_progress":
			hasHealProgCol = true
		case "last_health_date":
			hasLastHealthCol = true
		}
		return nil
	})

	hasOwnedTable := false
	var tblDummy int
	if tx.QueryRow("SELECT 1 FROM sqlite_master WHERE type='table' AND name='child_owned_species'", func(r SQLiteRow) error {
		tblDummy = r.Int(0)
		return nil
	}) == nil && tblDummy == 1 {
		hasOwnedTable = true
	}

	// 没有遗留宠物字段也没有遗留表的全新库直接跳过迁移
	if !hasPetNameCol && !hasActiveCompCol && !hasHealthCol && !hasOwnedTable {
		return nil
	}

	petNameExpr := "''"
	if hasPetNameCol {
		petNameExpr = "pet_name"
	}
	activeCompExpr := "NULL"
	if hasActiveCompCol {
		activeCompExpr = "active_companion"
	}
	healthExpr := "'normal'"
	if hasHealthCol {
		healthExpr = "pet_health"
	}
	healProgExpr := "0"
	if hasHealProgCol {
		healProgExpr = "heal_progress"
	}
	lastHealthExpr := "''"
	if hasLastHealthCol {
		lastHealthExpr = "last_health_date"
	}

	type migChild struct {
		id, famID, name, petName, petHealth, lastHealthDate string
		activeComp                                          *string
		xp, healProgress                                    int
		createdAt                                           int64
	}
	kids := make([]migChild, 0)
	querySQL := fmt.Sprintf(
		"SELECT id, family_id, name, %s, %s, %s, %s, %s, xp, created_at FROM children ORDER BY created_at ASC",
		petNameExpr, activeCompExpr, healthExpr, healProgExpr, lastHealthExpr,
	)
	_ = tx.Query(querySQL, func(r SQLiteRow) error {
		h := strings.TrimSpace(r.String(5))
		if h == "" {
			h = "normal"
		}
		kids = append(kids, migChild{
			id:             r.String(0),
			famID:          r.String(1),
			name:           r.String(2),
			petName:        strings.TrimSpace(r.String(3)),
			activeComp:     r.NullableString(4),
			petHealth:      h,
			healProgress:   r.Int(6),
			lastHealthDate: r.String(7),
			xp:             r.Int(8),
			createdAt:      r.Int64(9),
		})
		return nil
	})

	today := serverToday()
	for _, k := range kids {
		var existing int
		_ = tx.QueryRow("SELECT COUNT(*) FROM child_pets WHERE child_id = ?", func(r SQLiteRow) error {
			existing = r.Int(0)
			return nil
		}, k.id)
		if existing > 0 {
			// 如果是从老库刚升上来，把 children 上的健康度同步到激活宠物上
			if hasHealthCol {
				_, _ = tx.Exec(
					"UPDATE child_pets SET pet_health = ?, heal_progress = ?, last_health_date = ? WHERE child_id = ? AND is_active = 1 AND last_health_date = ''",
					k.petHealth, k.healProgress, k.lastHealthDate, k.id,
				)
			}
			continue
		}

		type ownedRow struct {
			speciesID   string
			adoptedDate string
		}
		ownedRows := make([]ownedRow, 0)
		if hasOwnedTable {
			_ = tx.Query("SELECT species_id, adopted_date FROM child_owned_species WHERE child_id = ? ORDER BY adopted_date ASC", func(r SQLiteRow) error {
				ownedRows = append(ownedRows, ownedRow{speciesID: r.String(0), adoptedDate: r.String(1)})
				return nil
			}, k.id)
		}

		activeSpecies := ""
		if k.activeComp != nil {
			activeSpecies = strings.TrimSpace(*k.activeComp)
		}
		// 仅当老孩子已发生过养成（拥有过图鉴/有XP/起过宠名/选过伴宠）时才为其补齐初始 b1，全新的 0 进度孩子留空由自己选初始蛋
		if len(ownedRows) == 0 && k.petName == "" && activeSpecies == "" && k.xp == 0 {
			continue
		}

		hasStarter := false
		for _, ow := range ownedRows {
			if ow.speciesID == "b0" || ow.speciesID == "b1" {
				hasStarter = true
				break
			}
		}
		if !hasStarter {
			starterDate := today
			if k.createdAt > 0 {
				starterDate = time.UnixMilli(k.createdAt).Format("2006-01-02")
			}
			ownedRows = append([]ownedRow{{speciesID: "b0", adoptedDate: starterDate}}, ownedRows...)
		}
		if activeSpecies == "" {
			activeSpecies = ownedRows[0].speciesID
		}

		activated := false
		for idx, ow := range ownedRows {
			isAct := 0
			if !activated && ow.speciesID == activeSpecies {
				isAct = 1
				activated = true
			} else if !activated && idx == len(ownedRows)-1 {
				isAct = 1
				activated = true
			}
			isCustom := 0
			pName := ""
			if isAct == 1 && k.petName != "" {
				pName = k.petName
				isCustom = 1
			} else {
				pName = formatDefaultPetName(k.name, s.speciesNameLocked(tx, k.famID, ow.speciesID), 1)
			}
			pHealth := "normal"
			pHealProg := 0
			pLastHealth := ""
			if isAct == 1 {
				pHealth = k.petHealth
				pHealProg = k.healProgress
				pLastHealth = k.lastHealthDate
			}
			cAt := k.createdAt
			if cAt <= 0 {
				cAt = nowMs()
			}
			if _, err := tx.Exec(
				"INSERT INTO child_pets (id, child_id, species_id, pet_name, is_custom_name, is_active, pet_health, heal_progress, last_health_date, adopted_date, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
				GenID("pet_"), k.id, ow.speciesID, pName, isCustom, isAct, pHealth, pHealProg, pLastHealth, ow.adoptedDate, cAt+int64(idx),
			); err != nil {
				return err
			}
		}
	}
	return nil
}

// migrateDiscoverModuleLocked 仅在升级到包含新发现页模块后的首次启动时，
// 为历史库中已保存过旧版 discover_modules（非空且非主动清空 []）的孩子自动补齐该模块。
func (s *Store) migrateDiscoverModuleLocked(tx *Tx, settingKey, moduleID string) error {
	var done string
	_ = tx.QueryRow("SELECT value FROM system_settings WHERE key = ?", func(r SQLiteRow) error {
		done = strings.TrimSpace(r.String(0))
		return nil
	}, settingKey)
	if done == "1" {
		return nil
	}

	type kidModUpdate struct {
		id  string
		raw string
	}
	updates := make([]kidModUpdate, 0)
	if err := tx.Query("SELECT id, COALESCE(discover_modules, '') FROM children", func(r SQLiteRow) error {
		trimmed := strings.TrimSpace(r.String(1))
		if trimmed == "" || trimmed == "null" {
			return nil
		}
		mods := parseDiscoverModulesJSON(trimmed)
		if len(mods) == 0 {
			return nil
		}
		for _, m := range mods {
			if m == moduleID {
				return nil
			}
		}
		mods = append(mods, moduleID)
		updates = append(updates, kidModUpdate{
			id:  r.String(0),
			raw: encodeDiscoverModulesJSON(mods),
		})
		return nil
	}); err != nil {
		return err
	}

	for _, u := range updates {
		if _, err := tx.Exec("UPDATE children SET discover_modules = ? WHERE id = ?", u.raw, u.id); err != nil {
			return err
		}
	}

	_, err := tx.Exec(
		`INSERT INTO system_settings (key, value, updated_at) VALUES (?, '1', ?)
		 ON CONFLICT(key) DO UPDATE SET value = '1', updated_at = excluded.updated_at`,
		settingKey, nowMs(),
	)
	return err
}

func (s *Store) migrateChildPetXPLocked(tx *Tx) error {
	var done string
	_ = tx.QueryRow("SELECT value FROM system_settings WHERE key = 'migrated_child_pet_xp_v1'", func(r SQLiteRow) error {
		done = strings.TrimSpace(r.String(0))
		return nil
	})
	if done == "1" {
		return nil
	}
	type kidXP struct {
		id string
		xp int
	}
	kids := make([]kidXP, 0)
	_ = tx.Query("SELECT id, xp FROM children WHERE xp > 0", func(r SQLiteRow) error {
		kids = append(kids, kidXP{id: r.String(0), xp: r.Int(1)})
		return nil
	})
	for _, k := range kids {
		var maxPetXP int
		_ = tx.QueryRow("SELECT COALESCE(MAX(xp), 0) FROM child_pets WHERE child_id = ?", func(r SQLiteRow) error {
			maxPetXP = r.Int(0)
			return nil
		}, k.id)
		if maxPetXP > 0 {
			continue
		}
		var firstPetID string
		_ = tx.QueryRow("SELECT id FROM child_pets WHERE child_id = ? ORDER BY created_at ASC LIMIT 1", func(r SQLiteRow) error {
			firstPetID = r.String(0)
			return nil
		}, k.id)
		if firstPetID != "" {
			if _, err := tx.Exec("UPDATE child_pets SET xp = ? WHERE id = ?", k.xp, firstPetID); err != nil {
				return err
			}
		}
	}
	_, err := tx.Exec(
		`INSERT INTO system_settings (key, value, updated_at) VALUES ('migrated_child_pet_xp_v1', '1', ?)
		 ON CONFLICT(key) DO UPDATE SET value = '1', updated_at = excluded.updated_at`,
		nowMs(),
	)
	return err
}

func (s *Store) listChildPetsLocked(tx *Tx, familyID, childID, childName string) ([]ChildPetDTO, *ChildPetDTO) {
	pets := make([]ChildPetDTO, 0)
	_ = tx.Query(
		"SELECT id, child_id, species_id, pet_name, is_custom_name, is_active, pet_health, heal_progress, COALESCE(xp, 0), adopted_date, created_at FROM child_pets WHERE child_id = ? ORDER BY created_at ASC",
		func(r SQLiteRow) error {
			spID := strings.TrimSpace(r.String(2))
			if spID == "" {
				spID = "b0"
			}
			pName := strings.TrimSpace(r.String(3))
			if pName == "" {
				pName = formatDefaultPetName(childName, s.speciesNameLocked(tx, familyID, spID), 1)
			}
			h := strings.TrimSpace(r.String(6))
			if h == "" {
				h = "normal"
			}
			petXP := r.Int(8)
			if petXP < 0 {
				petXP = 0
			}
			pets = append(pets, ChildPetDTO{
				ID:           r.String(0),
				ChildID:      r.String(1),
				SpeciesID:    spID,
				PetName:      pName,
				IsCustomName: r.Int(4) != 0,
				IsActive:     r.Int(5) != 0,
				PetHealth:    h,
				HealProgress: r.Int(7),
				HealTarget:   healTargetForHealth(h),
				XP:           petXP,
				Level:        LevelForXP(petXP),
				AdoptedDate:  r.String(9),
				CreatedAt:    r.Int64(10),
			})
			return nil
		}, childID,
	)
	if len(pets) == 0 {
		return pets, nil
	}
	activeIdx := -1
	for i := range pets {
		if pets[i].IsActive {
			activeIdx = i
			break
		}
	}
	if activeIdx < 0 {
		activeIdx = 0
		pets[0].IsActive = true
		_, _ = tx.Exec("UPDATE child_pets SET is_active = CASE WHEN id = ? THEN 1 ELSE 0 END WHERE child_id = ?", pets[0].ID, childID)
	}
	return pets, &pets[activeIdx]
}

func (s *Store) ensureColumn(table, col, ddl string) error {
	var exists bool
	err := s.db.WithLock(func(tx *Tx) error {
		return tx.Query(fmt.Sprintf("PRAGMA table_info(%s)", table), func(r SQLiteRow) error {
			if r.String(1) == col {
				exists = true
			}
			return nil
		})
	})
	if err != nil {
		return err
	}
	if !exists {
		return s.db.ExecRaw(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s", table, ddl))
	}
	return nil
}

func (s *Store) uniqueFamilyCodeLocked(tx *Tx) string {
	for i := 0; i < 10; i++ {
		code := GenFamilyCode()
		var dummy int
		err := tx.QueryRow("SELECT 1 FROM families WHERE family_code = ?", func(r SQLiteRow) error {
			dummy = r.Int(0)
			return nil
		}, code)
		_ = dummy
		if errors.Is(err, ErrNotFound) {
			return code
		}
	}
	return fmt.Sprintf("%s%d", GenFamilyCode(), rand.Intn(9))
}

const BuiltinAvatarCount = 12

func clampAvatarIdx(idx int) int {
	if idx < 0 || idx >= BuiltinAvatarCount {
		return 0
	}
	return idx
}

func avatarURL(kind, id string, hasData bool, updatedAt int64) string {
	if !hasData || id == "" {
		return ""
	}
	return fmt.Sprintf("/api/avatar/%s/%s?v=%d", kind, id, updatedAt)
}

func sanitizeAvatarData(raw string) (string, error) {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return "", nil
	}
	if len(clean) > 1*1024*1024 {
		return "", errors.New("头像图片过大，请裁剪或压缩后再试")
	}
	if strings.HasPrefix(clean, "data:image/") {
		comma := strings.IndexByte(clean, ',')
		if comma <= 0 || comma+1 >= len(clean) {
			return "", errors.New("头像图片格式无效")
		}
		b64 := strings.TrimSpace(clean[comma+1:])
		if _, err := base64.StdEncoding.DecodeString(b64); err != nil {
			return "", errors.New("头像图片 Base64 解码失败")
		}
		return clean[:comma+1] + b64, nil
	}
	if _, err := base64.StdEncoding.DecodeString(clean); err != nil {
		return "", errors.New("头像图片数据无效")
	}
	return "data:image/jpeg;base64," + clean, nil
}

func parseDataURLImage(raw string) (string, []byte, error) {
	b64 := strings.TrimSpace(raw)
	if b64 == "" {
		return "", nil, ErrNotFound
	}
	mimeType := "image/jpeg"
	if strings.HasPrefix(b64, "data:") {
		comma := strings.IndexByte(b64, ',')
		if comma > 5 {
			meta := b64[5:comma]
			if semi := strings.IndexByte(meta, ';'); semi > 0 {
				mimeType = meta[:semi]
			} else if meta != "" {
				mimeType = meta
			}
			b64 = b64[comma+1:]
		}
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil || len(decoded) == 0 {
		return "", nil, ErrNotFound
	}
	return mimeType, decoded, nil
}

/* ==================== Data Models ==================== */

type FamilyDTO struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	FamilyCode string `json:"family_code"`
	CreatedAt  int64  `json:"created_at,omitempty"`
}

type ParentDTO struct {
	ID              string `json:"id"`
	FamilyID        string `json:"family_id,omitempty"`
	Username        string `json:"username"`
	DisplayName     string `json:"display_name"`
	AvatarIdx       int    `json:"avatar_idx"`
	AvatarURL       string `json:"avatar_url"`
	IsOwner         bool   `json:"is_owner"`
	CanManageTasks  bool   `json:"can_manage_tasks"`
	CanManageFamily bool   `json:"can_manage_family"`
	HealthRole      string `json:"health_role"`
	CreatedAt       int64  `json:"created_at,omitempty"`
}

type AdminDTO struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
}

type TaskDTO struct {
	ID               string   `json:"id"`
	FamilyID         string   `json:"family_id,omitempty"`
	Emoji            string   `json:"emoji"`
	IconURL          string   `json:"icon_url"`
	Label            string   `json:"label"`
	Pts              int      `json:"pts"`
	Scope            string   `json:"scope"`
	TaskType         string   `json:"task_type"`
	DurationSec      int      `json:"duration_sec"`
	TargetCount      int      `json:"target_count"`
	MinDifficulty    string   `json:"min_difficulty,omitempty"`
	TimerMode        string   `json:"timer_mode"`
	RequirePhoto     bool     `json:"require_photo"`
	MaxPhotos        int      `json:"max_photos"`
	RepeatMode       string   `json:"repeat_mode"`
	RepeatDays       string   `json:"repeat_days"`
	DueDate          string   `json:"due_date"`
	Enabled          bool     `json:"enabled"`
	SortOrder        int      `json:"sort_order"`
	CreatedAt        int64    `json:"created_at,omitempty"`
	AssignedChildIDs []string `json:"assigned_child_ids,omitempty"`
}

type CheckinLogDTO struct {
	ID             string               `json:"id,omitempty"`
	TaskID         string               `json:"task_id,omitempty"`
	TaskLabel      string               `json:"task_label"`
	Pts            int                  `json:"pts"`
	ActualCount    *int                 `json:"actual_count"`
	ActualDuration *int                 `json:"actual_duration"`
	HasPhoto       bool                 `json:"has_photo"`
	PhotoURL       string               `json:"photo_url,omitempty"`
	AIReview       *AIPhotoReviewResult `json:"ai_review,omitempty"`
	LogType        string               `json:"log_type,omitempty"`
	CheckinDate    string               `json:"checkin_date,omitempty"`
	CreatedAt      int64                `json:"created_at"`
}

type PolaroidDTO struct {
	ID        string `json:"id"`
	AvatarIdx int    `json:"avatar_idx"`
	AvatarURL string `json:"avatar_url"`
	PetRef    string `json:"pet_ref"`
	PetName   string `json:"pet_name"`
	PetLv     int    `json:"pet_lv"`
	PhotoDate string `json:"photo_date"`
	Note      string `json:"note"`
	AICaption string `json:"ai_caption,omitempty"`
}

type ChildPetDTO struct {
	ID           string `json:"id"`
	ChildID      string `json:"child_id"`
	SpeciesID    string `json:"species_id"`
	PetName      string `json:"pet_name"`
	IsCustomName bool   `json:"is_custom_name"`
	IsActive     bool   `json:"is_active"`
	PetHealth    string `json:"pet_health"`
	HealProgress int    `json:"heal_progress"`
	HealTarget   int    `json:"heal_target"`
	XP           int    `json:"xp"`
	Level        int    `json:"level"`
	AdoptedDate  string `json:"adopted_date"`
	CreatedAt    int64  `json:"created_at"`
}

type EquippedBadgeDTO struct {
	ID            string `json:"id"`
	ChallengeID   string `json:"challenge_id"`
	BadgeName     string `json:"badge_name"`
	BadgeEmoji    string `json:"badge_emoji"`
	BadgeTier     string `json:"badge_tier"`
	TargetDays    int    `json:"target_days"`
	TaskLabel     string `json:"task_label"`
	CompletedDate string `json:"completed_date"`
}

type ChildSummaryDTO struct {
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	AvatarIdx           int               `json:"avatar_idx"`
	AvatarURL           string            `json:"avatar_url"`
	PetName             string            `json:"pet_name"`
	ActivePetID         string            `json:"active_pet_id"`
	NeedsStarterPet     bool              `json:"needs_starter_pet"`
	XP                  int               `json:"xp"`
	ActivePetXP         int               `json:"active_pet_xp"`
	Level               int               `json:"level"`
	Coupons             int               `json:"coupons"`
	ActiveCompanion     *string           `json:"active_companion"`
	Muted               bool              `json:"muted"`
	HasPin              bool              `json:"has_pin"`
	PetHealth           string            `json:"pet_health"`
	HealProgress        int               `json:"heal_progress"`
	HealTarget          int               `json:"heal_target"`
	Age                 int               `json:"age"`
	QuizDifficulty      string            `json:"quiz_difficulty"`
	DiscoverModules     []string          `json:"discover_modules"`
	HealthMetrics       []string          `json:"health_metrics"`
	MaxOwnedGroups      int               `json:"max_owned_groups"`
	UnreadLetters       int               `json:"unread_letters"`
	UnreadChat          int               `json:"unread_chat"`
	PendingFriends      int               `json:"pending_friend_requests"`
	AdventureXPToday    int               `json:"adventure_xp_today"`
	AdventureXPLimit    int               `json:"adventure_xp_limit"`
	AdventureWinsByDiff map[string]int    `json:"adventure_wins_by_diff,omitempty"`
	EquippedBadge       *EquippedBadgeDTO `json:"equipped_badge,omitempty"`
	BadgeCount          int               `json:"badge_count"`
	PetChatEnabled      bool              `json:"pet_chat_enabled"`
	PetChatNudgeAfter   int               `json:"pet_chat_nudge_after"`
	PetChatSleepStart   string            `json:"pet_chat_sleep_start"`
	PetChatStreak       int               `json:"pet_chat_streak"`
}

type ChildStateDTO struct {
	Family                  FamilyDTO           `json:"family"`
	ChildCount              int                 `json:"child_count"`
	Child                   ChildSummaryDTO     `json:"child"`
	Tasks                   []TaskDTO           `json:"tasks"`
	TodayDoneIDs            []string            `json:"today_done_ids"`
	TodayTaskCounts         map[string]int      `json:"today_task_counts,omitempty"`
	TodayPhotoCounts        map[string]int      `json:"today_photo_counts,omitempty"`
	ActiveChallenges        []ChildChallengeDTO `json:"active_challenges,omitempty"`
	AvailableChallengeCount int                 `json:"available_challenge_count"`
	Logs                    []CheckinLogDTO     `json:"logs"`
	Owned                   map[string]string   `json:"owned"`
	Pets                    []ChildPetDTO       `json:"pets"`
	Catalog                 []Species           `json:"catalog"`
	Polaroids               []PolaroidDTO       `json:"polaroids"`
	Today                   string              `json:"today"`
}

type AppReleaseDTO struct {
	ID           string `json:"id"`
	Platform     string `json:"platform"`
	VersionCode  int    `json:"version_code"`
	VersionName  string `json:"version_name"`
	ReleaseNotes string `json:"release_notes"`
	ForceUpdate  bool   `json:"force_update"`
	FileName     string `json:"file_name"`
	FileSize     int64  `json:"file_size"`
	SHA256       string `json:"sha256"`
	DownloadURL  string `json:"download_url"`
	CreatedAt    int64  `json:"created_at"`
}

/* ==================== Auth & Registration ==================== */

type RegisterFamilyInput struct {
	FamilyName    string `json:"familyName"`
	Username      string `json:"username"`
	DisplayName   string `json:"displayName"`
	Password      string `json:"password"`
	ChildName     string `json:"childName"`
	ChildUsername string `json:"childUsername"`
	ChildPassword string `json:"childPassword"`
}

type RegisterFamilyResult struct {
	Family       FamilyDTO `json:"family"`
	Parent       ParentDTO `json:"parent"`
	FirstChildID string    `json:"firstChildId"`
}

func (s *Store) RegisterFamily(in RegisterFamilyInput) (*RegisterFamilyResult, error) {
	cleanUser := strings.ToLower(strings.TrimSpace(in.Username))
	if len([]rune(cleanUser)) < 3 {
		return nil, errors.New("账号至少 3 个字符")
	}
	if len(in.Password) < 4 {
		return nil, errors.New("密码至少 4 位")
	}
	cleanChildUser, err := normalizeChildUsername(in.ChildUsername)
	if err != nil {
		return nil, err
	}
	if cleanChildUser != "" {
		if len(in.ChildPassword) < 4 {
			return nil, errors.New("孩子登录密码至少 4 位")
		}
	} else if in.ChildPassword != "" {
		return nil, errors.New("请先填写孩子登录账号")
	}

	var result *RegisterFamilyResult
	err = s.db.WithTx(func(tx *Tx) error {
		var existing string
		if e := tx.QueryRow("SELECT id FROM parents WHERE username = ?", func(r SQLiteRow) error {
			existing = r.String(0)
			return nil
		}, cleanUser); e == nil && existing != "" {
			return errors.New("该家长账号已被注册")
		}
		if cleanChildUser != "" {
			var dup string
			if e := tx.QueryRow("SELECT id FROM children WHERE username = ?", func(r SQLiteRow) error {
				dup = r.String(0)
				return nil
			}, cleanChildUser); e == nil && dup != "" {
				return errors.New("该孩子登录账号已被使用")
			}
		}

		now := nowMs()
		familyID := GenID("fam_")
		familyCode := s.uniqueFamilyCodeLocked(tx)
		parentID := GenID("par_")
		displayName := strings.TrimSpace(in.DisplayName)
		if displayName == "" {
			displayName = cleanUser
		}
		fName := strings.TrimSpace(in.FamilyName)
		if fName == "" {
			fName = displayName + "的家"
		}
		if _, err := tx.Exec(
			"INSERT INTO families (id, name, family_code, created_at) VALUES (?, ?, ?, ?)",
			familyID, fName, familyCode, now,
		); err != nil {
			return err
		}
		if _, err := tx.Exec(
			"INSERT INTO parents (id, family_id, username, display_name, password_hash, password_plain, health_role, is_owner, can_manage_tasks, can_manage_family, friend_code, created_at) VALUES (?, ?, ?, ?, ?, ?, 'editor', 1, 1, 1, ?, ?)",
			parentID, familyID, cleanUser, displayName, HashPassword(in.Password), in.Password, s.uniqueFriendCodeLocked(tx), now,
		); err != nil {
			return err
		}

		firstChildName := strings.TrimSpace(in.ChildName)
		if firstChildName == "" {
			firstChildName = "大宝"
		}
		childID := GenID("kid_")
		childPassHash := ""
		childPassPlain := ""
		if cleanChildUser != "" {
			childPassHash = HashPassword(in.ChildPassword)
			childPassPlain = in.ChildPassword
		}
		if _, err := tx.Exec(
			"INSERT INTO children (id, family_id, name, avatar_idx, username, password_hash, password_plain, pin, xp, coupons, friend_code, created_at) VALUES (?, ?, ?, 0, ?, ?, ?, '', 0, 0, ?, ?)",
			childID, familyID, firstChildName, cleanChildUser, childPassHash, childPassPlain, s.uniqueFriendCodeLocked(tx), now,
		); err != nil {
			return err
		}

		for idx, t := range DefaultTasks {
			if _, err := tx.Exec(
				"INSERT INTO tasks (id, family_id, emoji, label, pts, scope, enabled, sort_order, created_at) VALUES (?, ?, ?, ?, ?, 'all', 1, ?, ?)",
				GenID("tsk_"), familyID, t.Emoji, t.Label, t.Pts, idx, now,
			); err != nil {
				return err
			}
		}

		result = &RegisterFamilyResult{
			Family:       FamilyDTO{ID: familyID, Name: fName, FamilyCode: familyCode},
			Parent:       ParentDTO{ID: parentID, Username: cleanUser, DisplayName: displayName, FamilyID: familyID, IsOwner: true, CanManageTasks: true, CanManageFamily: true, HealthRole: "editor"},
			FirstChildID: childID,
		}
		return nil
	})
	return result, err
}

func (s *Store) VerifyAdminLogin(username, password string) *AdminDTO {
	clean := strings.ToLower(strings.TrimSpace(username))
	var adm AdminDTO
	var hash string
	err := s.db.WithLock(func(tx *Tx) error {
		return tx.QueryRow("SELECT id, username, display_name, password_hash FROM admins WHERE username = ?", func(r SQLiteRow) error {
			adm = AdminDTO{ID: r.String(0), Username: r.String(1), DisplayName: r.String(2)}
			hash = r.String(3)
			return nil
		}, clean)
	})
	if err != nil || !VerifyPassword(password, hash) {
		return nil
	}
	return &adm
}

func (s *Store) ChangeAdminPassword(adminID, oldPassword, newPassword string) error {
	if len(newPassword) < 4 {
		return errors.New("新密码至少 4 位")
	}
	return s.db.WithTx(func(tx *Tx) error {
		var hash string
		if err := tx.QueryRow("SELECT password_hash FROM admins WHERE id = ?", func(r SQLiteRow) error {
			hash = r.String(0)
			return nil
		}, adminID); err != nil {
			return errors.New("管理员不存在")
		}
		if !VerifyPassword(oldPassword, hash) {
			return errors.New("原密码不正确")
		}
		_, err := tx.Exec("UPDATE admins SET password_hash = ? WHERE id = ?", HashPassword(newPassword), adminID)
		return err
	})
}

func (s *Store) VerifyParentLogin(username, password string) (*ParentDTO, *FamilyDTO, error) {
	clean := strings.ToLower(strings.TrimSpace(username))
	var p ParentDTO
	var fam FamilyDTO
	var hash string
	err := s.db.WithLock(func(tx *Tx) error {
		if err := tx.QueryRow("SELECT id, family_id, username, display_name, password_hash, avatar_idx, LENGTH(avatar_data) > 0, avatar_updated_at, COALESCE(health_role, 'editor'), COALESCE(is_owner, 0), COALESCE(can_manage_tasks, 1), COALESCE(can_manage_family, 1) FROM parents WHERE username = ?", func(r SQLiteRow) error {
			pid := r.String(0)
			isOwner := r.Int(9) != 0
			p = ParentDTO{
				ID:              pid,
				FamilyID:        r.String(1),
				Username:        r.String(2),
				DisplayName:     r.String(3),
				AvatarIdx:       clampAvatarIdx(r.Int(5)),
				AvatarURL:       avatarURL("parent", pid, r.Int(6) != 0, r.Int64(7)),
				IsOwner:         isOwner,
				CanManageTasks:  isOwner || r.Int(10) != 0,
				CanManageFamily: isOwner || r.Int(11) != 0,
				HealthRole:      NormalizeParentHealthRole(r.String(8)),
			}
			if isOwner {
				p.HealthRole = "editor"
			}
			hash = r.String(4)
			return nil
		}, clean); err != nil {
			return ErrNotFound
		}
		return tx.QueryRow("SELECT id, name, family_code FROM families WHERE id = ?", func(r SQLiteRow) error {
			fam = FamilyDTO{ID: r.String(0), Name: r.String(1), FamilyCode: r.String(2)}
			return nil
		}, p.FamilyID)
	})
	if err != nil || !VerifyPassword(password, hash) {
		return nil, nil, errors.New("账号或密码不正确")
	}
	return &p, &fam, nil
}

func (s *Store) LoginChildByAccount(username, password string) (childID, familyID, familyCode string, err error) {
	clean := strings.ToLower(strings.TrimSpace(username))
	var hash string
	e := s.db.WithLock(func(tx *Tx) error {
		if err := tx.QueryRow("SELECT id, family_id, password_hash FROM children WHERE username = ?", func(r SQLiteRow) error {
			childID = r.String(0)
			familyID = r.String(1)
			hash = r.String(2)
			return nil
		}, clean); err != nil {
			return ErrNotFound
		}
		_ = tx.QueryRow("SELECT family_code FROM families WHERE id = ?", func(r SQLiteRow) error {
			familyCode = r.String(0)
			return nil
		}, familyID)
		return nil
	})
	if e != nil || hash == "" || !VerifyPassword(password, hash) {
		return "", "", "", errors.New("孩子账号或密码不正确")
	}
	return childID, familyID, familyCode, nil
}

func (s *Store) GetChildBasicProfile(childID string) (name string, avatarIdx int, avURL string) {
	_ = s.db.WithLock(func(tx *Tx) error {
		return tx.QueryRow("SELECT name, avatar_idx, LENGTH(avatar_data) > 0, avatar_updated_at FROM children WHERE id = ?", func(r SQLiteRow) error {
			name = r.String(0)
			avatarIdx = clampAvatarIdx(r.Int(1))
			avURL = avatarURL("child", childID, r.Int(2) != 0, r.Int64(3))
			return nil
		}, childID)
	})
	return name, avatarIdx, avURL
}

/* ==================== Child & Task Operations ==================== */

func isTaskActiveOnDate(t TaskDTO, dateStr string) bool {
	if t.RepeatMode == "once" {
		return t.DueDate == "" || t.DueDate == dateStr
	}
	if strings.TrimSpace(t.RepeatDays) == "" {
		return true
	}
	dt, err := time.Parse("2006-01-02", dateStr)
	if err != nil {
		return true
	}
	wd := int(dt.Weekday())
	if wd == 0 {
		wd = 7
	}
	target := fmt.Sprintf("%d", wd)
	for _, d := range strings.Split(t.RepeatDays, ",") {
		if strings.TrimSpace(d) == target {
			return true
		}
	}
	return false
}

func NormalizeMinDifficulty(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "easy", "normal", "hard":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "any"
	}
}

func adventureDiffRank(diff string) int {
	switch strings.ToLower(strings.TrimSpace(diff)) {
	case "easy":
		return 1
	case "normal":
		return 2
	case "hard":
		return 3
	default:
		return 0
	}
}

func parseAdventureWinCounts(raw string) map[string]int {
	out := map[string]int{"easy": 0, "normal": 0, "hard": 0}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	var m map[string]int
	if json.Unmarshal([]byte(raw), &m) == nil {
		for k, v := range m {
			lk := strings.ToLower(strings.TrimSpace(k))
			if (lk == "easy" || lk == "normal" || lk == "hard") && v > 0 {
				out[lk] = v
			}
		}
	}
	return out
}

func countQualifyingAdventureWins(counts map[string]int, minDiff string) int {
	reqRank := adventureDiffRank(minDiff)
	total := 0
	for k, v := range counts {
		if v > 0 && adventureDiffRank(k) >= reqRank {
			total += v
		}
	}
	return total
}

func NormalizeBadgeTier(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "bronze", "silver", "gold":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "gold"
	}
}

func (s *Store) getTasksForChildLocked(tx *Tx, familyID, childID, todayStr string) ([]TaskDTO, error) {
	tasks := make([]TaskDTO, 0)
	err := tx.Query(`
		SELECT t.id, t.emoji, t.icon_url, t.label, t.pts, t.scope, t.task_type, t.duration_sec, t.target_count, COALESCE(t.min_difficulty, 'any'), t.timer_mode, t.require_photo, COALESCE(t.max_photos, 1), t.repeat_mode, t.repeat_days, t.due_date, t.enabled, t.sort_order
		FROM tasks t
		WHERE t.family_id = ? AND t.enabled = 1
		  AND (
		    t.scope = 'all'
		    OR EXISTS (SELECT 1 FROM task_assignments ta WHERE ta.task_id = t.id AND ta.child_id = ?)
		  )
		ORDER BY t.sort_order ASC, t.created_at ASC
	`, func(r SQLiteRow) error {
		reqPhoto := r.Int(11) != 0
		t := TaskDTO{
			ID:            r.String(0),
			Emoji:         r.String(1),
			IconURL:       r.String(2),
			Label:         r.String(3),
			Pts:           r.Int(4),
			Scope:         r.String(5),
			TaskType:      r.String(6),
			DurationSec:   r.Int(7),
			TargetCount:   r.Int(8),
			MinDifficulty: NormalizeMinDifficulty(r.String(9)),
			TimerMode:     r.String(10),
			RequirePhoto:  reqPhoto,
			MaxPhotos:     NormalizeTaskMaxPhotos(reqPhoto, r.Int(12)),
			RepeatMode:    r.String(13),
			RepeatDays:    r.String(14),
			DueDate:       r.String(15),
			Enabled:       r.Int(16) != 0,
			SortOrder:     r.Int(17),
		}
		if todayStr == "" || isTaskActiveOnDate(t, todayStr) {
			tasks = append(tasks, t)
		}
		return nil
	}, familyID, childID)
	return tasks, err
}

func (s *Store) getCatalogForChildLocked(tx *Tx, familyID, childID string) ([]Species, error) {
	catalog := make([]Species, 0, len(BuiltinSpecies)+8)
	catalog = append(catalog, BuiltinSpecies...)
	err := tx.Query(`
		SELECT id, name, color, ear, acc, tail, mouth, base, hint, target_child_id, added_at
		FROM custom_species
		WHERE family_id = ? AND (target_child_id IS NULL OR target_child_id = ?)
		ORDER BY added_at ASC
	`, func(r SQLiteRow) error {
		catalog = append(catalog, Species{
			ID:            r.String(0),
			Name:          r.String(1),
			Color:         r.String(2),
			Ear:           r.String(3),
			Acc:           r.String(4),
			Tail:          r.String(5),
			Mouth:         r.String(6),
			Base:          r.String(7),
			Hint:          r.String(8),
			TargetChildID: r.NullableString(9),
			AddedAt:       r.Int64(10),
			Ahoge:         0,
		})
		return nil
	}, familyID, childID)
	return catalog, err
}

func (s *Store) getChildStateLocked(tx *Tx, familyID, childID, todayStr string) (*ChildStateDTO, error) {
	s.syncChildHealthLocked(tx, childID, todayStr)
	s.syncChildChallengesLocked(tx, childID, todayStr)
	var child ChildSummaryDTO
	var equippedBadgeID string
	err := tx.QueryRow(`
		SELECT id, name, avatar_idx, LENGTH(avatar_data) > 0, avatar_updated_at, xp, coupons, muted, pin, age, quiz_difficulty, adventure_win_date, adventure_win_xp, COALESCE(adventure_win_counts, '{}'), COALESCE(discover_modules, ''), COALESCE(max_owned_groups, 3), COALESCE(equipped_badge_id, ''), COALESCE(health_metrics, ''), COALESCE(pet_chat_enabled, 1), COALESCE(pet_chat_nudge_after, 4), COALESCE(pet_chat_sleep_start, '21:00'), COALESCE(pet_chat_count_date, ''), COALESCE(pet_chat_count_today, 0)
		FROM children WHERE id = ? AND family_id = ?
	`, func(r SQLiteRow) error {
		cid := r.String(0)
		advDate := r.String(11)
		advXP := 0
		advWins := map[string]int{"easy": 0, "normal": 0, "hard": 0}
		if advDate == todayStr {
			advXP = r.Int(12)
			advWins = parseAdventureWinCounts(r.String(13))
		}
		equippedBadgeID = strings.TrimSpace(r.String(16))
		petChatStreak := 0
		if r.String(21) == todayStr && r.Int(22) > 0 {
			petChatStreak = r.Int(22)
		}
		child = ChildSummaryDTO{
			ID:                  cid,
			Name:                r.String(1),
			AvatarIdx:           clampAvatarIdx(r.Int(2)),
			AvatarURL:           avatarURL("child", cid, r.Int(3) != 0, r.Int64(4)),
			XP:                  r.Int(5),
			Coupons:             r.Int(6),
			Muted:               r.Int(7) != 0,
			HasPin:              r.String(8) != "",
			PetHealth:           "normal",
			HealTarget:          0,
			Age:                 NormalizeAge(r.Int(9)),
			QuizDifficulty:      NormalizeDifficulty(r.String(10)),
			DiscoverModules:     parseDiscoverModulesJSON(r.String(14)),
			HealthMetrics:       parseChildHealthMetricsJSON(r.String(17)),
			MaxOwnedGroups:      NormalizeMaxOwnedGroups(r.Int(15)),
			AdventureXPToday:    advXP,
			AdventureXPLimit:    DailyAdventureXPLimit,
			AdventureWinsByDiff: advWins,
			PetChatEnabled:      r.Int(18) != 0,
			PetChatNudgeAfter:   NormalizePetChatNudgeAfter(r.Int(19)),
			PetChatSleepStart:   NormalizePetChatSleepStart(r.String(20)),
			PetChatStreak:       petChatStreak,
		}
		return nil
	}, childID, familyID)
	if err != nil {
		return nil, err
	}
	var badgeCount int
	_ = tx.QueryRow("SELECT COUNT(*) FROM child_challenges WHERE child_id = ? AND status = 'completed'", func(r SQLiteRow) error {
		badgeCount = r.Int(0)
		return nil
	}, childID)
	child.BadgeCount = badgeCount
	if equippedBadgeID != "" {
		child.EquippedBadge = s.loadEquippedBadgeLocked(tx, childID, equippedBadgeID)
	}
	pets, activePet := s.listChildPetsLocked(tx, familyID, childID, child.Name)
	if activePet != nil {
		child.ActivePetID = activePet.ID
		child.PetName = activePet.PetName
		spRef := activePet.SpeciesID
		child.ActiveCompanion = &spRef
		child.PetHealth = activePet.PetHealth
		child.HealProgress = activePet.HealProgress
		child.HealTarget = activePet.HealTarget
		child.ActivePetXP = activePet.XP
		child.Level = LevelForXP(activePet.XP)
		child.NeedsStarterPet = false
	} else {
		child.ActivePetXP = 0
		child.Level = 0
		child.NeedsStarterPet = true
	}
	var unreadLetters int
	_ = tx.QueryRow(
		"SELECT COUNT(*) FROM family_letters WHERE child_id = ? AND sender_role = 'parent' AND is_read = 0",
		func(r SQLiteRow) error {
			unreadLetters = r.Int(0)
			return nil
		}, childID,
	)
	child.UnreadLetters = unreadLetters

	_ = s.syncFamilyGroupLocked(tx, familyID)

	var unreadChat, unreadGroupChat, pendingFriends int
	_ = tx.QueryRow(
		"SELECT COUNT(*) FROM chat_messages WHERE receiver_type = 'child' AND receiver_id = ? AND is_read = 0",
		func(r SQLiteRow) error {
			unreadChat = r.Int(0)
			return nil
		}, childID,
	)
	_ = tx.QueryRow(
		`SELECT COUNT(*) FROM chat_messages cm
		 JOIN chat_group_members gm ON cm.receiver_type = 'group' AND cm.receiver_id = gm.group_id
		 WHERE gm.member_type = 'child' AND gm.member_id = ?
		   AND cm.created_at > gm.last_read_at
		   AND NOT (cm.sender_type = 'child' AND cm.sender_id = ?)`,
		func(r SQLiteRow) error {
			unreadGroupChat = r.Int(0)
			return nil
		}, childID, childID,
	)
	_ = tx.QueryRow(
		"SELECT COUNT(*) FROM friend_requests WHERE to_child_id = ? AND status = 'pending'",
		func(r SQLiteRow) error {
			pendingFriends = r.Int(0)
			return nil
		}, childID,
	)
	child.UnreadChat = unreadChat + unreadGroupChat
	child.PendingFriends = pendingFriends

	var fam FamilyDTO
	_ = tx.QueryRow("SELECT id, name, family_code FROM families WHERE id = ?", func(r SQLiteRow) error {
		fam = FamilyDTO{ID: r.String(0), Name: r.String(1), FamilyCode: r.String(2)}
		return nil
	}, familyID)

	allAssignedTasks, err := s.getTasksForChildLocked(tx, familyID, childID, "")
	if err != nil {
		return nil, err
	}
	taskMap := make(map[string]TaskDTO, len(allAssignedTasks))
	tasks := make([]TaskDTO, 0, len(allAssignedTasks))
	taskInToday := make(map[string]bool)
	for _, t := range allAssignedTasks {
		taskMap[t.ID] = t
		if todayStr == "" || isTaskActiveOnDate(t, todayStr) {
			tasks = append(tasks, t)
			taskInToday[t.ID] = true
		}
	}

	activeChallenges := make([]ChildChallengeDTO, 0)
	claimedSet := make(map[string]bool)
	_ = tx.Query(`
		SELECT cc.id, cc.challenge_id, ch.task_id, ch.task_label, ch.title, ch.target_days,
		       ch.badge_name, ch.badge_emoji, COALESCE(ch.badge_tier, 'gold'), ch.bonus_xp, ch.bonus_coupons,
		       cc.status, cc.claimed_date, cc.current_streak, cc.last_checkin_date
		FROM child_challenges cc
		JOIN checkin_challenges ch ON ch.id = cc.challenge_id
		WHERE cc.child_id = ? AND cc.family_id = ?
		ORDER BY cc.created_at DESC
	`, func(r SQLiteRow) error {
		chID := r.String(1)
		claimedSet[chID] = true
		if r.String(11) != "active" {
			return nil
		}
		tid := r.String(2)
		activeChallenges = append(activeChallenges, ChildChallengeDTO{
			ID:              r.String(0),
			ChallengeID:     chID,
			TaskID:          tid,
			TaskLabel:       r.String(3),
			Title:           r.String(4),
			TargetDays:      r.Int(5),
			BadgeName:       r.String(6),
			BadgeEmoji:      r.String(7),
			BadgeTier:       NormalizeBadgeTier(r.String(8)),
			BonusXP:         r.Int(9),
			BonusCoupons:    r.Int(10),
			Status:          "active",
			ClaimedDate:     r.String(12),
			CurrentStreak:   r.Int(13),
			LastCheckinDate: r.String(14),
		})
		return nil
	}, childID, familyID)

	availChallengeCount := 0
	_ = tx.Query(`
		SELECT id, scope, target_child_ids_json
		FROM checkin_challenges
		WHERE family_id = ? AND enabled = 1
	`, func(r SQLiteRow) error {
		chID := r.String(0)
		if claimedSet[chID] {
			return nil
		}
		if challengeAppliesToChild(r.String(1), parseTargetChildIDsJSON(r.String(2)), childID) {
			availChallengeCount++
		}
		return nil
	}, familyID)

	// 若进行中的挑战关联的任务今天本不在排期中（如周一三五任务但在周二），仍纳入今日列表以防断签
	for _, ch := range activeChallenges {
		if !taskInToday[ch.TaskID] {
			if t, ok := taskMap[ch.TaskID]; ok {
				tasks = append(tasks, t)
				taskInToday[ch.TaskID] = true
			}
		}
	}

	logs := make([]CheckinLogDTO, 0)
	todayCounts := make(map[string]int)
	todayPhotoCounts := make(map[string]int)
	_ = tx.Query(`
		SELECT id, task_id, task_label, pts, actual_count, actual_duration, LENGTH(photo_data) > 0, checkin_date, created_at, COALESCE(ai_review, ''), COALESCE(log_type, 'checkin')
		FROM checkin_logs WHERE child_id = ? ORDER BY created_at ASC
	`, func(r SQLiteRow) error {
		id := r.String(0)
		tid := r.String(1)
		hasPhoto := r.Int(6) != 0
		photoURL := ""
		if hasPhoto {
			photoURL = "/api/checkin-photo/" + id
		}
		var aiRev *AIPhotoReviewResult
		if rawRev := strings.TrimSpace(r.String(9)); rawRev != "" {
			var parsedRev AIPhotoReviewResult
			if json.Unmarshal([]byte(rawRev), &parsedRev) == nil && strings.TrimSpace(parsedRev.Comment) != "" {
				aiRev = &parsedRev
			}
		}
		logType := strings.TrimSpace(r.String(10))
		if logType == "" {
			logType = "checkin"
		}
		cDate := r.String(7)
		if cDate == todayStr && tid != "" {
			if logType == "checkin" {
				todayCounts[tid]++
			}
			if hasPhoto {
				todayPhotoCounts[tid]++
			}
		}
		logs = append(logs, CheckinLogDTO{
			ID:             id,
			TaskID:         tid,
			TaskLabel:      r.String(2),
			Pts:            r.Int(3),
			ActualCount:    r.NullableInt(4),
			ActualDuration: r.NullableInt(5),
			HasPhoto:       hasPhoto,
			PhotoURL:       photoURL,
			AIReview:       aiRev,
			LogType:        logType,
			CheckinDate:    cDate,
			CreatedAt:      r.Int64(8),
		})
		return nil
	}, childID)
	todayDone := computeTodayDoneIDs(tasks, todayCounts)
	for i := range activeChallenges {
		activeChallenges[i].TodayChecked = todayCounts[activeChallenges[i].TaskID] > 0
	}

	owned := make(map[string]string)
	for _, p := range pets {
		if _, exists := owned[p.SpeciesID]; !exists {
			owned[p.SpeciesID] = p.AdoptedDate
		}
	}

	catalog, err := s.getCatalogForChildLocked(tx, familyID, childID)
	if err != nil {
		return nil, err
	}

	polaroids := make([]PolaroidDTO, 0)
	_ = tx.Query(`
		SELECT id, avatar_idx, LENGTH(avatar_data) > 0, created_at, pet_ref, pet_name, pet_lv, photo_date, note, COALESCE(ai_caption, '')
		FROM polaroids WHERE child_id = ? ORDER BY photo_date DESC, created_at DESC
	`, func(r SQLiteRow) error {
		pid := r.String(0)
		polaroids = append(polaroids, PolaroidDTO{
			ID:        pid,
			AvatarIdx: clampAvatarIdx(r.Int(1)),
			AvatarURL: avatarURL("polaroid", pid, r.Int(2) != 0, r.Int64(3)),
			PetRef:    r.String(4),
			PetName:   r.String(5),
			PetLv:     r.Int(6),
			PhotoDate: r.String(7),
			Note:      r.String(8),
			AICaption: r.String(9),
		})
		return nil
	}, childID)

	childCount := 1
	_ = tx.QueryRow("SELECT COUNT(*) FROM children WHERE family_id = ?", func(r SQLiteRow) error {
		childCount = r.Int(0)
		return nil
	}, familyID)

	return &ChildStateDTO{
		Family:                  fam,
		ChildCount:              childCount,
		Child:                   child,
		Tasks:                   tasks,
		TodayDoneIDs:            todayDone,
		TodayTaskCounts:         todayCounts,
		TodayPhotoCounts:        todayPhotoCounts,
		ActiveChallenges:        activeChallenges,
		AvailableChallengeCount: availChallengeCount,
		Logs:                    logs,
		Owned:                   owned,
		Pets:                    pets,
		Catalog:                 catalog,
		Polaroids:               polaroids,
		Today:                   todayStr,
	}, nil
}

func (s *Store) GetChildState(familyID, childID, todayStr string) (*ChildStateDTO, error) {
	var st *ChildStateDTO
	err := s.db.WithLock(func(tx *Tx) error {
		var e error
		st, e = s.getChildStateLocked(tx, familyID, childID, todayStr)
		return e
	})
	return st, err
}

type CheckinResult struct {
	LogID              string                 `json:"logId"`
	Task               TaskDTO                `json:"task"`
	Pts                int                    `json:"pts"`
	HealUsed           int                    `json:"healUsed"`
	GrownXP            int                    `json:"grownXp"`
	PrevLv             int                    `json:"prevLv"`
	NewLv              int                    `json:"newLv"`
	NewXP              int                    `json:"newXp"`
	ActualCount        *int                   `json:"actualCount"`
	ActualDuration     *int                   `json:"actualDuration"`
	HasPhoto           bool                   `json:"hasPhoto"`
	PhotoURL           string                 `json:"photoUrl,omitempty"`
	UnlockedChallenges []UnlockedChallengeDTO `json:"unlocked_challenges,omitempty"`
	State              *ChildStateDTO         `json:"state"`
}

func sanitizeCheckinPhotoData(raw string) (string, error) {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return "", nil
	}
	if len(clean) > 3*1024*1024 {
		return "", errors.New("打卡照片过大，请压缩后再试")
	}
	if strings.HasPrefix(clean, "data:image/") {
		comma := strings.IndexByte(clean, ',')
		if comma <= 0 || comma+1 >= len(clean) {
			return "", errors.New("打卡照片格式无效")
		}
		b64 := strings.TrimSpace(clean[comma+1:])
		if _, err := base64.StdEncoding.DecodeString(b64); err != nil {
			return "", errors.New("打卡照片 Base64 解码失败")
		}
		return clean[:comma+1] + b64, nil
	}
	// 兼容纯 base64 JPEG 字符串
	if _, err := base64.StdEncoding.DecodeString(clean); err != nil {
		return "", errors.New("打卡照片数据无效")
	}
	return "data:image/jpeg;base64," + clean, nil
}

func (s *Store) GetCheckinPhoto(logID string) (string, []byte, error) {
	var photoData string
	err := s.db.WithLock(func(tx *Tx) error {
		return tx.QueryRow("SELECT photo_data FROM checkin_logs WHERE id = ?", func(r SQLiteRow) error {
			photoData = r.String(0)
			return nil
		}, logID)
	})
	if err != nil || strings.TrimSpace(photoData) == "" {
		return "", nil, ErrNotFound
	}
	return parseDataURLImage(photoData)
}

func (s *Store) GetAvatarImage(kind, id string) (string, []byte, error) {
	var q string
	switch kind {
	case "parent":
		q = "SELECT avatar_data FROM parents WHERE id = ?"
	case "child":
		q = "SELECT avatar_data FROM children WHERE id = ?"
	case "polaroid":
		q = "SELECT avatar_data FROM polaroids WHERE id = ?"
	default:
		return "", nil, ErrNotFound
	}
	var avatarData string
	err := s.db.WithLock(func(tx *Tx) error {
		return tx.QueryRow(q, func(r SQLiteRow) error {
			avatarData = r.String(0)
			return nil
		}, id)
	})
	if err != nil || strings.TrimSpace(avatarData) == "" {
		return "", nil, ErrNotFound
	}
	return parseDataURLImage(avatarData)
}

func (s *Store) CheckinTask(familyID, childID, taskID, todayStr string, actualCountIn, actualDurationIn *int, rawPhotoData string) (*CheckinResult, error) {
	cleanPhoto, err := sanitizeCheckinPhotoData(rawPhotoData)
	if err != nil {
		return nil, err
	}
	var res *CheckinResult
	err = s.db.WithTx(func(tx *Tx) error {
		var curXP int
		var advWinDate, advWinCountsRaw string
		if err := tx.QueryRow("SELECT xp, adventure_win_date, COALESCE(adventure_win_counts, '{}') FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			curXP = r.Int(0)
			advWinDate = r.String(1)
			advWinCountsRaw = r.String(2)
			return nil
		}, childID, familyID); err != nil {
			return errors.New("孩子档案不存在")
		}

		var task TaskDTO
		if err := tx.QueryRow(`
			SELECT t.id, t.family_id, t.emoji, t.label, t.pts, t.scope, t.task_type, t.duration_sec, t.target_count, COALESCE(t.min_difficulty, 'any'), t.timer_mode, t.require_photo, COALESCE(t.max_photos, 1), t.enabled, t.sort_order
			FROM tasks t
			WHERE t.id = ? AND t.family_id = ? AND t.enabled = 1
			  AND (
			    t.scope = 'all'
			    OR EXISTS (SELECT 1 FROM task_assignments ta WHERE ta.task_id = t.id AND ta.child_id = ?)
			  )
		`, func(r SQLiteRow) error {
			reqPhoto := r.Int(11) != 0
			task = TaskDTO{
				ID:            r.String(0),
				FamilyID:      r.String(1),
				Emoji:         r.String(2),
				Label:         r.String(3),
				Pts:           r.Int(4),
				Scope:         r.String(5),
				TaskType:      r.String(6),
				DurationSec:   r.Int(7),
				TargetCount:   r.Int(8),
				MinDifficulty: NormalizeMinDifficulty(r.String(9)),
				TimerMode:     r.String(10),
				RequirePhoto:  reqPhoto,
				MaxPhotos:     NormalizeTaskMaxPhotos(reqPhoto, r.Int(12)),
				Enabled:       r.Int(13) != 0,
				SortOrder:     r.Int(14),
			}
			return nil
		}, taskID, familyID, childID); err != nil {
			return errors.New("该任务未分配给你或已停用")
		}

		maxAllowed := taskMaxCheckins(task)
		var todayCount int
		_ = tx.QueryRow("SELECT COUNT(*) FROM checkin_logs WHERE child_id = ? AND task_id = ? AND checkin_date = ? AND COALESCE(log_type, 'checkin') = 'checkin'", func(r SQLiteRow) error {
			todayCount = r.Int(0)
			return nil
		}, childID, taskID, todayStr)
		if todayCount >= maxAllowed {
			if maxAllowed <= 1 {
				return errors.New("今天这项已经打过卡啦")
			}
			return fmt.Errorf("这项任务今天已完成 %d/%d 次打卡啦！", todayCount, maxAllowed)
		}

		var actualCount *int
		var actualDuration *int
		if task.TaskType == "rope_jump" {
			cnt := 0
			if actualCountIn != nil && *actualCountIn > 0 {
				cnt = *actualCountIn
			}
			dur := task.DurationSec
			if actualDurationIn != nil && *actualDurationIn > 0 {
				dur = *actualDurationIn
			}
			if dur < 1 {
				dur = 1
			}
			if cnt < task.TargetCount {
				return fmt.Errorf("这次跳了 %d 个，还差 %d 个达标哦！", cnt, task.TargetCount-cnt)
			}
			actualCount = &cnt
			actualDuration = &dur
		} else if task.TaskType == "adventure" {
			reqWins := clampInt(task.TargetCount, 1, 10)
			todayWinsMap := map[string]int{"easy": 0, "normal": 0, "hard": 0}
			if advWinDate == todayStr {
				todayWinsMap = parseAdventureWinCounts(advWinCountsRaw)
			}
			qualifying := countQualifyingAdventureWins(todayWinsMap, task.MinDifficulty)
			if qualifying < reqWins {
				return fmt.Errorf("需要先在冒险闯关击败拖延怪 %d 次（今日已达标 %d 次）", reqWins, qualifying)
			}
			actualCount = &qualifying
		} else if actualDurationIn != nil && *actualDurationIn > 0 {
			dur := *actualDurationIn
			actualDuration = &dur
		}

		s.syncChildHealthLocked(tx, childID, todayStr)
		var prevPetXP int
		hasPet := false
		_ = tx.QueryRow(
			"SELECT COALESCE(xp, 0) FROM child_pets WHERE child_id = ? ORDER BY is_active DESC, created_at ASC LIMIT 1",
			func(r SQLiteRow) error {
				prevPetXP = r.Int(0)
				hasPet = true
				return nil
			}, childID,
		)
		prevLv := 0
		if hasPet {
			prevLv = LevelForXP(prevPetXP)
		} else {
			prevLv = LevelForXP(curXP)
		}
		newXP, healUsed, grownXP, _, _, err := s.applyEarnedPointsLocked(tx, childID, task.Pts)
		if err != nil {
			return err
		}
		newLv := prevLv
		if hasPet {
			newLv = LevelForXP(prevPetXP + grownXP)
		} else {
			newLv = LevelForXP(newXP)
		}
		logID := GenID("log_")

		if _, err := tx.Exec(
			"INSERT INTO checkin_logs (id, family_id, child_id, task_id, task_label, pts, actual_count, actual_duration, photo_data, log_type, checkin_date, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'checkin', ?, ?)",
			logID, familyID, childID, task.ID, task.Label, task.Pts, actualCount, actualDuration, cleanPhoto, todayStr, nowMs(),
		); err != nil {
			return err
		}
		unlocked := s.advanceChallengesOnCheckinLocked(tx, familyID, childID, task.ID, todayStr)
		_, _ = tx.Exec("UPDATE children SET pet_chat_count_today = 0 WHERE id = ? AND family_id = ?", childID, familyID)

		st, err := s.getChildStateLocked(tx, familyID, childID, todayStr)
		if err != nil {
			return err
		}
		photoURL := ""
		if cleanPhoto != "" {
			photoURL = "/api/checkin-photo/" + logID
		}
		res = &CheckinResult{
			LogID:              logID,
			Task:               task,
			Pts:                task.Pts,
			HealUsed:           healUsed,
			GrownXP:            grownXP,
			PrevLv:             prevLv,
			NewLv:              newLv,
			NewXP:              newXP,
			ActualCount:        actualCount,
			ActualDuration:     actualDuration,
			HasPhoto:           cleanPhoto != "",
			PhotoURL:           photoURL,
			UnlockedChallenges: unlocked,
			State:              st,
		}
		return nil
	})
	return res, err
}

// UploadTaskPhoto 允许孩子在完成打卡后继续上传该任务的分享照片（直到达到当日 max_photos 上限），不重复发放成长值或虚增打卡次数。
func (s *Store) UploadTaskPhoto(familyID, childID, taskID, todayStr, rawPhotoData string) (*CheckinResult, error) {
	cleanPhoto, err := sanitizeCheckinPhotoData(rawPhotoData)
	if err != nil {
		return nil, err
	}
	if cleanPhoto == "" {
		return nil, errors.New("请先拍一张照片哦")
	}
	var res *CheckinResult
	err = s.db.WithTx(func(tx *Tx) error {
		if err := tx.QueryRow("SELECT 1 FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			return nil
		}, childID, familyID); err != nil {
			return errors.New("孩子档案不存在")
		}

		var task TaskDTO
		if err := tx.QueryRow(`
			SELECT t.id, t.family_id, t.emoji, t.label, t.pts, t.scope, t.task_type, t.duration_sec, t.target_count, t.timer_mode, t.require_photo, COALESCE(t.max_photos, 1), t.enabled, t.sort_order
			FROM tasks t
			WHERE t.id = ? AND t.family_id = ? AND t.enabled = 1
			  AND (
			    t.scope = 'all'
			    OR EXISTS (SELECT 1 FROM task_assignments ta WHERE ta.task_id = t.id AND ta.child_id = ?)
			  )
		`, func(r SQLiteRow) error {
			reqPhoto := r.Int(10) != 0
			task = TaskDTO{
				ID:           r.String(0),
				FamilyID:     r.String(1),
				Emoji:        r.String(2),
				Label:        r.String(3),
				Pts:          r.Int(4),
				Scope:        r.String(5),
				TaskType:     r.String(6),
				DurationSec:  r.Int(7),
				TargetCount:  r.Int(8),
				TimerMode:    r.String(9),
				RequirePhoto: reqPhoto,
				MaxPhotos:    NormalizeTaskMaxPhotos(reqPhoto, r.Int(11)),
				Enabled:      r.Int(12) != 0,
				SortOrder:    r.Int(13),
			}
			return nil
		}, taskID, familyID, childID); err != nil {
			return errors.New("该任务未分配给你或已停用")
		}
		if !task.RequirePhoto {
			return errors.New("该任务未开启拍照记录")
		}

		var todayCheckins int
		_ = tx.QueryRow(
			"SELECT COUNT(*) FROM checkin_logs WHERE child_id = ? AND task_id = ? AND checkin_date = ? AND COALESCE(log_type, 'checkin') = 'checkin'",
			func(r SQLiteRow) error {
				todayCheckins = r.Int(0)
				return nil
			}, childID, taskID, todayStr,
		)
		if todayCheckins <= 0 {
			return errors.New("请先完成一次打卡再上传分享照片哦")
		}

		maxPhotos := taskMaxCheckins(task)
		var todayPhotoCount int
		_ = tx.QueryRow(
			"SELECT COUNT(*) FROM checkin_logs WHERE child_id = ? AND task_id = ? AND checkin_date = ? AND LENGTH(photo_data) > 0",
			func(r SQLiteRow) error {
				todayPhotoCount = r.Int(0)
				return nil
			}, childID, taskID, todayStr,
		)
		if todayPhotoCount >= maxPhotos {
			return fmt.Errorf("这项任务今天已经分享 %d/%d 张照片啦！", todayPhotoCount, maxPhotos)
		}

		var attachLogID string
		_ = tx.QueryRow(
			"SELECT id FROM checkin_logs WHERE child_id = ? AND task_id = ? AND checkin_date = ? AND COALESCE(log_type, 'checkin') = 'checkin' AND LENGTH(photo_data) = 0 ORDER BY created_at ASC LIMIT 1",
			func(r SQLiteRow) error {
				attachLogID = r.String(0)
				return nil
			}, childID, taskID, todayStr,
		)

		targetLogID := attachLogID
		if targetLogID != "" {
			if _, err := tx.Exec(
				"UPDATE checkin_logs SET photo_data = ?, ai_review = '' WHERE id = ?",
				cleanPhoto, targetLogID,
			); err != nil {
				return err
			}
		} else {
			targetLogID = GenID("log_")
			if _, err := tx.Exec(
				"INSERT INTO checkin_logs (id, family_id, child_id, task_id, task_label, pts, actual_count, actual_duration, photo_data, log_type, checkin_date, created_at) VALUES (?, ?, ?, ?, ?, 0, NULL, NULL, ?, 'photo', ?, ?)",
				targetLogID, familyID, childID, task.ID, task.Label, cleanPhoto, todayStr, nowMs(),
			); err != nil {
				return err
			}
		}

		st, err := s.getChildStateLocked(tx, familyID, childID, todayStr)
		if err != nil {
			return err
		}
		res = &CheckinResult{
			LogID:    targetLogID,
			Task:     task,
			Pts:      0,
			HasPhoto: true,
			PhotoURL: "/api/checkin-photo/" + targetLogID,
			State:    st,
		}
		return nil
	})
	return res, err
}

func (s *Store) UndoLastCheckin(familyID, childID, todayStr string) (*CheckinLogDTO, *ChildStateDTO, error) {
	var undone *CheckinLogDTO
	var st *ChildStateDTO
	err := s.db.WithTx(func(tx *Tx) error {
		var last CheckinLogDTO
		if err := tx.QueryRow(
			"SELECT id, task_id, task_label, pts, actual_count, actual_duration, checkin_date, created_at FROM checkin_logs WHERE child_id = ? AND family_id = ? AND COALESCE(log_type, 'checkin') = 'checkin' ORDER BY created_at DESC LIMIT 1",
			func(r SQLiteRow) error {
				last = CheckinLogDTO{
					ID:             r.String(0),
					TaskID:         r.String(1),
					TaskLabel:      r.String(2),
					Pts:            r.Int(3),
					ActualCount:    r.NullableInt(4),
					ActualDuration: r.NullableInt(5),
					CheckinDate:    r.String(6),
					CreatedAt:      r.Int64(7),
				}
				return nil
			}, childID, familyID,
		); err != nil {
			return errors.New("还没有可撤销的打卡记录")
		}
		if _, err := tx.Exec("DELETE FROM checkin_logs WHERE id = ?", last.ID); err != nil {
			return err
		}
		if err := s.revertEarnedPointsLocked(tx, childID, last.Pts); err != nil {
			return err
		}
		s.revertChallengesOnUndoLocked(tx, familyID, childID, last.TaskID, last.CheckinDate)
		undone = &last
		if todayStr != "" {
			st, _ = s.getChildStateLocked(tx, familyID, childID, todayStr)
		}
		return nil
	})
	return undone, st, err
}

func (s *Store) ParentCheckin(familyID, childID, taskID, todayStr string) error {
	return s.db.WithTx(func(tx *Tx) error {
		if err := tx.QueryRow("SELECT 1 FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			return nil
		}, childID, familyID); err != nil {
			return errors.New("孩子档案不存在")
		}
		var label string
		var pts, reqPhotoInt, maxPhotosInt int
		if err := tx.QueryRow(`
			SELECT t.label, t.pts, t.require_photo, COALESCE(t.max_photos, 1)
			FROM tasks t
			WHERE t.id = ? AND t.family_id = ? AND t.enabled = 1
			  AND (
			    t.scope = 'all'
			    OR EXISTS (SELECT 1 FROM task_assignments ta WHERE ta.task_id = t.id AND ta.child_id = ?)
			  )
		`, func(r SQLiteRow) error {
			label = r.String(0)
			pts = r.Int(1)
			reqPhotoInt = r.Int(2)
			maxPhotosInt = r.Int(3)
			return nil
		}, taskID, familyID, childID); err != nil {
			return errors.New("该任务未分配给该孩子或已停用")
		}
		maxAllowed := NormalizeTaskMaxPhotos(reqPhotoInt != 0, maxPhotosInt)
		var todayCount int
		_ = tx.QueryRow("SELECT COUNT(*) FROM checkin_logs WHERE child_id = ? AND task_id = ? AND checkin_date = ? AND COALESCE(log_type, 'checkin') = 'checkin'", func(r SQLiteRow) error {
			todayCount = r.Int(0)
			return nil
		}, childID, taskID, todayStr)
		if todayCount >= maxAllowed {
			if maxAllowed <= 1 {
				return errors.New("今天这项已经打过卡啦")
			}
			return fmt.Errorf("这项任务今天已完成 %d/%d 次打卡啦", todayCount, maxAllowed)
		}
		logID := GenID("log_")
		if _, err := tx.Exec(
			"INSERT INTO checkin_logs (id, family_id, child_id, task_id, task_label, pts, actual_count, actual_duration, photo_data, log_type, checkin_date, created_at) VALUES (?, ?, ?, ?, ?, ?, NULL, NULL, '', 'checkin', ?, ?)",
			logID, familyID, childID, taskID, label, pts, todayStr, nowMs(),
		); err != nil {
			return err
		}
		s.syncChildHealthLocked(tx, childID, todayStr)
		if _, _, _, _, _, err := s.applyEarnedPointsLocked(tx, childID, pts); err != nil {
			return err
		}
		_ = s.advanceChallengesOnCheckinLocked(tx, familyID, childID, taskID, todayStr)
		_, _ = tx.Exec("UPDATE children SET pet_chat_count_today = 0 WHERE id = ? AND family_id = ?", childID, familyID)
		return nil
	})
}

func (s *Store) UndoTaskCheckin(familyID, childID, taskID, todayStr string) (*CheckinLogDTO, error) {
	var undone *CheckinLogDTO
	err := s.db.WithTx(func(tx *Tx) error {
		var last CheckinLogDTO
		if err := tx.QueryRow(
			"SELECT id, task_id, task_label, pts, checkin_date, created_at FROM checkin_logs WHERE child_id = ? AND family_id = ? AND task_id = ? AND checkin_date = ? AND COALESCE(log_type, 'checkin') = 'checkin' ORDER BY created_at DESC LIMIT 1",
			func(r SQLiteRow) error {
				last = CheckinLogDTO{
					ID:          r.String(0),
					TaskID:      r.String(1),
					TaskLabel:   r.String(2),
					Pts:         r.Int(3),
					CheckinDate: r.String(4),
					CreatedAt:   r.Int64(5),
				}
				return nil
			}, childID, familyID, taskID, todayStr,
		); err != nil {
			return errors.New("今日尚未打卡该任务")
		}
		if _, err := tx.Exec("DELETE FROM checkin_logs WHERE id = ?", last.ID); err != nil {
			return err
		}
		if err := s.revertEarnedPointsLocked(tx, childID, last.Pts); err != nil {
			return err
		}
		s.revertChallengesOnUndoLocked(tx, familyID, childID, last.TaskID, last.CheckinDate)
		undone = &last
		return nil
	})
	return undone, err
}

func periodDateRange(period, dateStr string) (string, string) {
	dt, err := time.Parse("2006-01-02", dateStr)
	if err != nil {
		dt = time.Now()
	}
	switch period {
	case "week":
		wd := int(dt.Weekday())
		if wd == 0 {
			wd = 7
		}
		start := dt.AddDate(0, 0, -(wd - 1))
		end := start.AddDate(0, 0, 6)
		return start.Format("2006-01-02"), end.Format("2006-01-02")
	case "month":
		start := time.Date(dt.Year(), dt.Month(), 1, 0, 0, 0, 0, dt.Location())
		end := start.AddDate(0, 1, -1)
		return start.Format("2006-01-02"), end.Format("2006-01-02")
	case "year":
		start := time.Date(dt.Year(), 1, 1, 0, 0, 0, 0, dt.Location())
		end := time.Date(dt.Year(), 12, 31, 0, 0, 0, 0, dt.Location())
		return start.Format("2006-01-02"), end.Format("2006-01-02")
	default:
		s := dt.Format("2006-01-02")
		return s, s
	}
}

type CheckinSummaryRow struct {
	TaskLabel     string `json:"task_label"`
	Count         int    `json:"count"`
	TotalPts      int    `json:"total_pts"`
	TotalDuration int    `json:"total_duration"`
	TotalCount    int    `json:"total_count"`
}

func (s *Store) GetParentCheckinLogs(familyID, childID, period, dateStr string) (map[string]any, error) {
	startDate, endDate := periodDateRange(period, dateStr)
	type logRow struct {
		ID             string               `json:"id"`
		ChildID        string               `json:"child_id"`
		ChildName      string               `json:"child_name"`
		TaskID         string               `json:"task_id"`
		TaskLabel      string               `json:"task_label"`
		Pts            int                  `json:"pts"`
		ActualCount    *int                 `json:"actual_count"`
		ActualDuration *int                 `json:"actual_duration"`
		HasPhoto       bool                 `json:"has_photo"`
		PhotoURL       string               `json:"photo_url,omitempty"`
		AIReview       *AIPhotoReviewResult `json:"ai_review,omitempty"`
		LogType        string               `json:"log_type,omitempty"`
		CheckinDate    string               `json:"checkin_date"`
		CreatedAt      int64                `json:"created_at"`
	}
	logs := make([]logRow, 0)
	summaryMap := make(map[string]*CheckinSummaryRow)
	summaryOrder := make([]string, 0)

	err := s.db.WithLock(func(tx *Tx) error {
		q := `
			SELECT cl.id, cl.child_id, COALESCE(c.name, '孩子'), cl.task_id, cl.task_label, cl.pts,
			       cl.actual_count, cl.actual_duration, LENGTH(cl.photo_data) > 0, cl.checkin_date, cl.created_at,
			       COALESCE(cl.ai_review, ''), COALESCE(cl.log_type, 'checkin')
			FROM checkin_logs cl
			LEFT JOIN children c ON c.id = cl.child_id
			WHERE cl.family_id = ? AND cl.checkin_date >= ? AND cl.checkin_date <= ?`
		args := []any{familyID, startDate, endDate}
		if childID != "" {
			q += " AND cl.child_id = ?"
			args = append(args, childID)
		}
		q += " ORDER BY cl.checkin_date DESC, cl.created_at DESC LIMIT 500"

		return tx.Query(q, func(r SQLiteRow) error {
			id := r.String(0)
			hasPhoto := r.Int(8) != 0
			photoURL := ""
			if hasPhoto {
				photoURL = "/api/checkin-photo/" + id
			}
			var aiRev *AIPhotoReviewResult
			if rawRev := strings.TrimSpace(r.String(11)); rawRev != "" {
				var parsed AIPhotoReviewResult
				if json.Unmarshal([]byte(rawRev), &parsed) == nil && parsed.Comment != "" {
					aiRev = &parsed
				}
			}
			logType := strings.TrimSpace(r.String(12))
			if logType == "" {
				logType = "checkin"
			}
			row := logRow{
				ID:             id,
				ChildID:        r.String(1),
				ChildName:      r.String(2),
				TaskID:         r.String(3),
				TaskLabel:      r.String(4),
				Pts:            r.Int(5),
				ActualCount:    r.NullableInt(6),
				ActualDuration: r.NullableInt(7),
				HasPhoto:       hasPhoto,
				PhotoURL:       photoURL,
				AIReview:       aiRev,
				LogType:        logType,
				CheckinDate:    r.String(9),
				CreatedAt:      r.Int64(10),
			}
			logs = append(logs, row)

			sm, ok := summaryMap[row.TaskLabel]
			if !ok {
				sm = &CheckinSummaryRow{TaskLabel: row.TaskLabel}
				summaryMap[row.TaskLabel] = sm
				summaryOrder = append(summaryOrder, row.TaskLabel)
			}
			if logType != "photo" {
				sm.Count++
			}
			sm.TotalPts += row.Pts
			if row.ActualDuration != nil {
				sm.TotalDuration += *row.ActualDuration
			}
			if row.ActualCount != nil {
				sm.TotalCount += *row.ActualCount
			}
			return nil
		}, args...)
	})
	if err != nil {
		return nil, err
	}
	summary := make([]CheckinSummaryRow, 0, len(summaryOrder))
	for _, k := range summaryOrder {
		summary = append(summary, *summaryMap[k])
	}
	return map[string]any{
		"start_date": startDate,
		"end_date":   endDate,
		"logs":       logs,
		"summary":    summary,
	}, nil
}

func (s *Store) UpdateChildProfile(familyID, childID string, petName *string, activeCompSet bool, activeComp *string, muted *bool) error {
	return s.db.WithTx(func(tx *Tx) error {
		var childName string
		var curMuted int
		if err := tx.QueryRow("SELECT name, muted FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			childName = r.String(0)
			curMuted = r.Int(1)
			return nil
		}, childID, familyID); err != nil {
			return ErrNotFound
		}
		if muted != nil {
			if *muted {
				curMuted = 1
			} else {
				curMuted = 0
			}
			if _, err := tx.Exec("UPDATE children SET muted = ? WHERE id = ? AND family_id = ?", curMuted, childID, familyID); err != nil {
				return err
			}
		}
		if activeCompSet && activeComp != nil && strings.TrimSpace(*activeComp) != "" {
			if err := s.setActiveChildPetLocked(tx, familyID, childID, childName, "", strings.TrimSpace(*activeComp)); err != nil {
				return err
			}
		}
		if petName != nil {
			if _, err := s.updateChildPetNameLocked(tx, familyID, childID, childName, "", *petName); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) updateChildPetNameLocked(tx *Tx, familyID, childID, childName, petID, petName string) (string, error) {
	pets, activePet := s.listChildPetsLocked(tx, familyID, childID, childName)
	if len(pets) == 0 {
		return "", errors.New("请先选择你的第一位初始宠物蛋")
	}
	target := activePet
	if cleanPetID := strings.TrimSpace(petID); cleanPetID != "" {
		found := false
		for i := range pets {
			if pets[i].ID == cleanPetID {
				target = &pets[i]
				found = true
				break
			}
		}
		if !found {
			return "", errors.New("未找到对应的宠物档案")
		}
	}
	if target == nil {
		return "", errors.New("未找到对应的宠物档案")
	}
	cleanInput := truncateRunes(strings.TrimSpace(petName), 16)
	isCustom := 1
	finalName := cleanInput
	if finalName == "" {
		isCustom = 0
		finalName = formatDefaultPetName(childName, s.speciesNameLocked(tx, familyID, target.SpeciesID), 1)
	}
	if _, err := tx.Exec("UPDATE child_pets SET pet_name = ?, is_custom_name = ? WHERE id = ? AND child_id = ?", finalName, isCustom, target.ID, childID); err != nil {
		return "", err
	}
	return finalName, nil
}

func (s *Store) UpdateChildPetName(familyID, childID, petID, petName string) (string, error) {
	var finalName string
	err := s.db.WithTx(func(tx *Tx) error {
		var childName string
		if err := tx.QueryRow("SELECT name FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			childName = r.String(0)
			return nil
		}, childID, familyID); err != nil {
			return ErrNotFound
		}
		var e error
		finalName, e = s.updateChildPetNameLocked(tx, familyID, childID, childName, petID, petName)
		return e
	})
	return finalName, err
}

func (s *Store) setActiveChildPetLocked(tx *Tx, familyID, childID, childName, petID, speciesID string) error {
	pets, _ := s.listChildPetsLocked(tx, familyID, childID, childName)
	var target *ChildPetDTO
	if cleanPetID := strings.TrimSpace(petID); cleanPetID != "" {
		for i := range pets {
			if pets[i].ID == cleanPetID {
				target = &pets[i]
				break
			}
		}
	} else if cleanSpID := strings.TrimSpace(speciesID); cleanSpID != "" {
		for i := range pets {
			if pets[i].SpeciesID == cleanSpID {
				target = &pets[i]
				break
			}
		}
	}
	if target == nil {
		return errors.New("未找到已领养的对应宠物")
	}
	if _, err := tx.Exec("UPDATE child_pets SET is_active = CASE WHEN id = ? THEN 1 ELSE 0 END WHERE child_id = ?", target.ID, childID); err != nil {
		return err
	}
	// 若切回的健康宠物长期未上场，刷新健康同步基准为今日，避免切回来立刻被误判缺席
	if target.PetHealth == "" || target.PetHealth == "normal" {
		_, _ = tx.Exec("UPDATE child_pets SET last_health_date = ? WHERE id = ?", serverToday(), target.ID)
	}
	return nil
}

func (s *Store) SetActiveChildPet(familyID, childID, petID, speciesID string) error {
	return s.db.WithTx(func(tx *Tx) error {
		var childName string
		if err := tx.QueryRow("SELECT name FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			childName = r.String(0)
			return nil
		}, childID, familyID); err != nil {
			return ErrNotFound
		}
		return s.setActiveChildPetLocked(tx, familyID, childID, childName, petID, speciesID)
	})
}

func (s *Store) ChooseStarterPet(familyID, childID, speciesID string, mystery bool, petName, todayStr string) (*Species, *ChildPetDTO, *ChildStateDTO, error) {
	var chosen *Species
	var createdPet *ChildPetDTO
	var st *ChildStateDTO
	if todayStr == "" {
		todayStr = serverToday()
	}
	err := s.db.WithTx(func(tx *Tx) error {
		var childName string
		if err := tx.QueryRow("SELECT name FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			childName = r.String(0)
			return nil
		}, childID, familyID); err != nil {
			return errors.New("孩子档案不存在")
		}
		pets, _ := s.listChildPetsLocked(tx, familyID, childID, childName)
		if len(pets) > 0 {
			return errors.New("你已经选好第一位初始宠物啦，快去图鉴集齐更多伙伴吧！")
		}
		catalog, err := s.getCatalogForChildLocked(tx, familyID, childID)
		if err != nil {
			return err
		}
		if len(catalog) == 0 {
			return errors.New("暂无可选宠物")
		}
		var target *Species
		if mystery || strings.TrimSpace(speciesID) == "" {
			pick := catalog[rand.Intn(len(catalog))]
			target = &pick
		} else {
			for i := range catalog {
				if catalog[i].ID == speciesID {
					target = &catalog[i]
					break
				}
			}
			if target == nil {
				return errors.New("图鉴宠物不存在")
			}
		}
		cleanInput := truncateRunes(strings.TrimSpace(petName), 16)
		isCustom := 1
		finalName := cleanInput
		if finalName == "" {
			isCustom = 0
			finalName = formatDefaultPetName(childName, target.Name, 1)
		}
		newPet := ChildPetDTO{
			ID:           GenID("pet_"),
			ChildID:      childID,
			SpeciesID:    target.ID,
			PetName:      finalName,
			IsCustomName: isCustom == 1,
			IsActive:     true,
			PetHealth:    "normal",
			HealProgress: 0,
			HealTarget:   0,
			XP:           0,
			Level:        0,
			AdoptedDate:  todayStr,
			CreatedAt:    nowMs(),
		}
		if _, err := tx.Exec(
			"INSERT INTO child_pets (id, child_id, species_id, pet_name, is_custom_name, is_active, pet_health, heal_progress, last_health_date, xp, adopted_date, created_at) VALUES (?, ?, ?, ?, ?, 1, 'normal', 0, ?, 0, ?, ?)",
			newPet.ID, newPet.ChildID, newPet.SpeciesID, newPet.PetName, isCustom, todayStr, newPet.AdoptedDate, newPet.CreatedAt,
		); err != nil {
			return err
		}
		chosen = target
		createdPet = &newPet
		st, err = s.getChildStateLocked(tx, familyID, childID, todayStr)
		return err
	})
	return chosen, createdPet, st, err
}

func (s *Store) AdoptSpecies(familyID, childID, speciesID string, mystery bool, petName, todayStr string) (*Species, *ChildPetDTO, *ChildStateDTO, error) {
	var adopted *Species
	var adoptedPet *ChildPetDTO
	var st *ChildStateDTO
	if todayStr == "" {
		todayStr = serverToday()
	}
	err := s.db.WithTx(func(tx *Tx) error {
		var xp, coupons int
		var childName string
		if err := tx.QueryRow("SELECT name, xp, coupons FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			childName = r.String(0)
			xp = r.Int(1)
			coupons = r.Int(2)
			return nil
		}, childID, familyID); err != nil {
			return errors.New("孩子档案不存在")
		}
		const matureXP = 200
		const eggCost = 25
		pets, _ := s.listChildPetsLocked(tx, familyID, childID, childName)
		for _, p := range pets {
			if p.XP < matureXP {
				lvName := Levels[0].Name
				if p.Level >= 0 && p.Level < len(Levels) {
					lvName = Levels[p.Level].Name
				}
				return fmt.Errorf("当前领养的「%s」还未成熟（%s · %d/%d 成长值），培养成为守护兽后才可领取新的蛋哦", p.PetName, lvName, p.XP, matureXP)
			}
		}
		surplusXP := xp - matureXP
		useCoupon := false
		if coupons > 0 {
			useCoupon = true
		} else if surplusXP >= eggCost {
			useCoupon = false
		} else if xp < matureXP {
			return fmt.Errorf("达到成熟期（%d 成长值）后，富余成长值满 %d 点即可直接兑换宠物蛋", matureXP, eggCost)
		} else {
			return fmt.Errorf("富余成长值不足 %d 点（当前富余 %d 点），继续打卡攒成长值吧", eggCost, surplusXP)
		}
		if mystery && xp < 120 {
			return errors.New("神秘蛋需要达到「成年体（120 成长值）」才解锁哦")
		}
		catalog, err := s.getCatalogForChildLocked(tx, familyID, childID)
		if err != nil {
			return err
		}
		owned := make(map[string]int)
		for _, p := range pets {
			owned[p.SpeciesID]++
		}

		var target *Species
		if mystery {
			unowned := make([]Species, 0)
			for _, sp := range catalog {
				if owned[sp.ID] == 0 {
					unowned = append(unowned, sp)
				}
			}
			if len(unowned) == 0 {
				return errors.New("图鉴已经全部集齐啦！")
			}
			pick := unowned[rand.Intn(len(unowned))]
			target = &pick
		} else {
			for i := range catalog {
				if catalog[i].ID == speciesID {
					target = &catalog[i]
					break
				}
			}
			if target == nil {
				return errors.New("图鉴伙伴不存在")
			}
			if owned[target.ID] > 0 {
				return errors.New("已经领养过这位伙伴啦")
			}
		}

		if useCoupon {
			if _, err := tx.Exec("UPDATE children SET coupons = coupons - 1 WHERE id = ?", childID); err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec("UPDATE children SET xp = MAX(?, xp - ?) WHERE id = ?", matureXP, eggCost, childID); err != nil {
				return err
			}
		}
		cleanInput := truncateRunes(strings.TrimSpace(petName), 16)
		isCustom := 1
		finalName := cleanInput
		if finalName == "" {
			isCustom = 0
			finalName = formatDefaultPetName(childName, target.Name, 1)
		}
		isAct := 0
		if len(pets) == 0 {
			isAct = 1
		}
		newPet := ChildPetDTO{
			ID:           GenID("pet_"),
			ChildID:      childID,
			SpeciesID:    target.ID,
			PetName:      finalName,
			IsCustomName: isCustom == 1,
			IsActive:     isAct == 1,
			PetHealth:    "normal",
			HealProgress: 0,
			HealTarget:   0,
			XP:           0,
			Level:        0,
			AdoptedDate:  todayStr,
			CreatedAt:    nowMs(),
		}
		if _, err := tx.Exec(
			"INSERT INTO child_pets (id, child_id, species_id, pet_name, is_custom_name, is_active, pet_health, heal_progress, last_health_date, xp, adopted_date, created_at) VALUES (?, ?, ?, ?, ?, ?, 'normal', 0, ?, 0, ?, ?)",
			newPet.ID, newPet.ChildID, newPet.SpeciesID, newPet.PetName, isCustom, isAct, todayStr, newPet.AdoptedDate, newPet.CreatedAt,
		); err != nil {
			return err
		}
		adopted = target
		adoptedPet = &newPet
		st, err = s.getChildStateLocked(tx, familyID, childID, todayStr)
		return err
	})
	return adopted, adoptedPet, st, err
}

func (s *Store) UpdateParentAvatar(familyID, parentID string, avatarIdx *int, avatarData *string) (*ParentDTO, error) {
	var cleanData string
	var setData bool
	if avatarData != nil {
		var err error
		cleanData, err = sanitizeAvatarData(*avatarData)
		if err != nil {
			return nil, err
		}
		setData = true
	}
	var out ParentDTO
	err := s.db.WithTx(func(tx *Tx) error {
		var curIdx int
		var curData, username, displayName string
		var updatedAt int64
		if err := tx.QueryRow(
			"SELECT username, display_name, avatar_idx, avatar_data, avatar_updated_at FROM parents WHERE id = ? AND family_id = ?",
			func(r SQLiteRow) error {
				username = r.String(0)
				displayName = r.String(1)
				curIdx = clampAvatarIdx(r.Int(2))
				curData = r.String(3)
				updatedAt = r.Int64(4)
				return nil
			}, parentID, familyID,
		); err != nil {
			return ErrNotFound
		}
		if avatarIdx != nil {
			curIdx = clampAvatarIdx(*avatarIdx)
			if !setData || cleanData == "" {
				curData = ""
				updatedAt = nowMs()
			}
		}
		if setData {
			curData = cleanData
			updatedAt = nowMs()
		}
		if _, err := tx.Exec(
			"UPDATE parents SET avatar_idx = ?, avatar_data = ?, avatar_updated_at = ? WHERE id = ? AND family_id = ?",
			curIdx, curData, updatedAt, parentID, familyID,
		); err != nil {
			return err
		}
		out = ParentDTO{
			ID:          parentID,
			FamilyID:    familyID,
			Username:    username,
			DisplayName: displayName,
			AvatarIdx:   curIdx,
			AvatarURL:   avatarURL("parent", parentID, curData != "", updatedAt),
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *Store) UpdateChildAvatar(familyID, childID string, avatarIdx *int, avatarData *string, todayStr string) (*ChildStateDTO, error) {
	var cleanData string
	var setData bool
	if avatarData != nil {
		var err error
		cleanData, err = sanitizeAvatarData(*avatarData)
		if err != nil {
			return nil, err
		}
		setData = true
	}
	var st *ChildStateDTO
	err := s.db.WithTx(func(tx *Tx) error {
		var curIdx int
		var curData string
		var updatedAt int64
		if err := tx.QueryRow(
			"SELECT avatar_idx, avatar_data, avatar_updated_at FROM children WHERE id = ? AND family_id = ?",
			func(r SQLiteRow) error {
				curIdx = clampAvatarIdx(r.Int(0))
				curData = r.String(1)
				updatedAt = r.Int64(2)
				return nil
			}, childID, familyID,
		); err != nil {
			return ErrNotFound
		}
		if avatarIdx != nil {
			curIdx = clampAvatarIdx(*avatarIdx)
			if !setData || cleanData == "" {
				curData = ""
				updatedAt = nowMs()
			}
		}
		if setData {
			curData = cleanData
			updatedAt = nowMs()
		}
		if _, err := tx.Exec(
			"UPDATE children SET avatar_idx = ?, avatar_data = ?, avatar_updated_at = ? WHERE id = ? AND family_id = ?",
			curIdx, curData, updatedAt, childID, familyID,
		); err != nil {
			return err
		}
		var e error
		st, e = s.getChildStateLocked(tx, familyID, childID, todayStr)
		return e
	})
	return st, err
}

func (s *Store) TakePolaroid(familyID, childID string, avatarIdx int, noteText, todayStr string) (map[string]any, *ChildStateDTO, error) {
	var photo map[string]any
	var st *ChildStateDTO
	err := s.db.WithTx(func(tx *Tx) error {
		var kidAvatarIdx int
		var childName, kidAvatarData string
		if err := tx.QueryRow("SELECT name, avatar_idx, avatar_data FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			childName = r.String(0)
			kidAvatarIdx = clampAvatarIdx(r.Int(1))
			kidAvatarData = r.String(2)
			return nil
		}, childID, familyID); err != nil {
			return errors.New("孩子档案不存在")
		}
		var dup string
		if err := tx.QueryRow("SELECT id FROM polaroids WHERE child_id = ? AND photo_date = ?", func(r SQLiteRow) error {
			dup = r.String(0)
			return nil
		}, childID, todayStr); err == nil && dup != "" {
			return errors.New("今天的合影已经拍过啦，明天再来拍一张吧！")
		}
		_, activePet := s.listChildPetsLocked(tx, familyID, childID, childName)
		petRef := "main"
		petSnapName := ""
		petLv := 0
		if activePet != nil {
			if activePet.SpeciesID != "" {
				petRef = activePet.SpeciesID
			}
			petSnapName = activePet.PetName
			petLv = LevelForXP(activePet.XP)
		}
		id := GenID("pho_")
		note := truncateRunes(strings.TrimSpace(noteText), 24)
		if _, err := tx.Exec(
			"INSERT INTO polaroids (id, family_id, child_id, avatar_idx, avatar_data, pet_ref, pet_name, pet_lv, photo_date, note, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			id, familyID, childID, kidAvatarIdx, kidAvatarData, petRef, petSnapName, petLv, todayStr, note, nowMs(),
		); err != nil {
			return err
		}
		photo = map[string]any{"id": id, "photo_date": todayStr}
		var e error
		st, e = s.getChildStateLocked(tx, familyID, childID, todayStr)
		return e
	})
	return photo, st, err
}

/* ==================== Parent Operations ==================== */

func (s *Store) getFamilyTasksWithAssignmentsLocked(tx *Tx, familyID string) ([]TaskDTO, error) {
	tasks := make([]TaskDTO, 0)
	if err := tx.Query(
		"SELECT id, family_id, emoji, icon_url, label, pts, scope, task_type, duration_sec, target_count, COALESCE(min_difficulty, 'any'), timer_mode, require_photo, COALESCE(max_photos, 1), repeat_mode, repeat_days, due_date, enabled, sort_order, created_at FROM tasks WHERE family_id = ? ORDER BY sort_order ASC, created_at ASC",
		func(r SQLiteRow) error {
			reqPhoto := r.Int(12) != 0
			tasks = append(tasks, TaskDTO{
				ID:               r.String(0),
				FamilyID:         r.String(1),
				Emoji:            r.String(2),
				IconURL:          r.String(3),
				Label:            r.String(4),
				Pts:              r.Int(5),
				Scope:            r.String(6),
				TaskType:         r.String(7),
				DurationSec:      r.Int(8),
				TargetCount:      r.Int(9),
				MinDifficulty:    NormalizeMinDifficulty(r.String(10)),
				TimerMode:        r.String(11),
				RequirePhoto:     reqPhoto,
				MaxPhotos:        NormalizeTaskMaxPhotos(reqPhoto, r.Int(13)),
				RepeatMode:       r.String(14),
				RepeatDays:       r.String(15),
				DueDate:          r.String(16),
				Enabled:          r.Int(17) != 0,
				SortOrder:        r.Int(18),
				CreatedAt:        r.Int64(19),
				AssignedChildIDs: make([]string, 0),
			})
			return nil
		}, familyID,
	); err != nil {
		return nil, err
	}
	assignMap := make(map[string][]string)
	_ = tx.Query(`
		SELECT ta.task_id, ta.child_id
		FROM task_assignments ta
		JOIN tasks t ON t.id = ta.task_id
		WHERE t.family_id = ?
	`, func(r SQLiteRow) error {
		tid := r.String(0)
		assignMap[tid] = append(assignMap[tid], r.String(1))
		return nil
	}, familyID)

	for i := range tasks {
		if ids, ok := assignMap[tasks[i].ID]; ok {
			tasks[i].AssignedChildIDs = ids
		}
	}
	return tasks, nil
}

func (s *Store) GetParentOverview(familyID, parentID, todayStr string) (map[string]any, error) {
	var out map[string]any
	err := s.db.WithLock(func(tx *Tx) error {
		var fam FamilyDTO
		if err := tx.QueryRow("SELECT id, name, family_code, created_at FROM families WHERE id = ?", func(r SQLiteRow) error {
			fam = FamilyDTO{ID: r.String(0), Name: r.String(1), FamilyCode: r.String(2), CreatedAt: r.Int64(3)}
			return nil
		}, familyID); err != nil {
			return err
		}
		var parent ParentDTO
		_ = tx.QueryRow("SELECT id, username, display_name, avatar_idx, LENGTH(avatar_data) > 0, avatar_updated_at, COALESCE(health_role, 'editor'), COALESCE(is_owner, 0), COALESCE(can_manage_tasks, 1), COALESCE(can_manage_family, 1) FROM parents WHERE id = ?", func(r SQLiteRow) error {
			pid := r.String(0)
			isOwner := r.Int(7) != 0
			parent = ParentDTO{
				ID:              pid,
				Username:        r.String(1),
				DisplayName:     r.String(2),
				AvatarIdx:       clampAvatarIdx(r.Int(3)),
				AvatarURL:       avatarURL("parent", pid, r.Int(4) != 0, r.Int64(5)),
				IsOwner:         isOwner,
				CanManageTasks:  isOwner || r.Int(8) != 0,
				CanManageFamily: isOwner || r.Int(9) != 0,
				HealthRole:      NormalizeParentHealthRole(r.String(6)),
			}
			if isOwner {
				parent.HealthRole = "editor"
			}
			return nil
		}, parentID)

		parents := make([]ParentDTO, 0)
		_ = tx.Query("SELECT id, username, display_name, avatar_idx, LENGTH(avatar_data) > 0, avatar_updated_at, COALESCE(health_role, 'editor'), COALESCE(is_owner, 0), COALESCE(can_manage_tasks, 1), COALESCE(can_manage_family, 1), created_at FROM parents WHERE family_id = ? ORDER BY created_at ASC", func(r SQLiteRow) error {
			pid := r.String(0)
			isOwner := r.Int(7) != 0
			dto := ParentDTO{
				ID:              pid,
				Username:        r.String(1),
				DisplayName:     r.String(2),
				AvatarIdx:       clampAvatarIdx(r.Int(3)),
				AvatarURL:       avatarURL("parent", pid, r.Int(4) != 0, r.Int64(5)),
				IsOwner:         isOwner,
				CanManageTasks:  isOwner || r.Int(8) != 0,
				CanManageFamily: isOwner || r.Int(9) != 0,
				HealthRole:      NormalizeParentHealthRole(r.String(6)),
				CreatedAt:       r.Int64(10),
			}
			if isOwner {
				dto.HealthRole = "editor"
			}
			parents = append(parents, dto)
			return nil
		}, familyID)

		type rawKid struct {
			id, name, username, passHash, pin, quizDiff, discoverRaw, healthRaw string
			avatarIdx, xp, coupons, age, maxOwnedGroups                         int
			hasAvatarData                                                       bool
			avatarUpdatedAt                                                     int64
			petChatEnabled                                                      bool
			petChatNudgeAfter, petChatStreak                                    int
			petChatSleepStart                                                   string
		}
		kidIDs := make([]string, 0)
		_ = tx.Query("SELECT id FROM children WHERE family_id = ? ORDER BY created_at ASC", func(r SQLiteRow) error {
			kidIDs = append(kidIDs, r.String(0))
			return nil
		}, familyID)
		for _, kidID := range kidIDs {
			s.syncChildHealthLocked(tx, kidID, todayStr)
		}
		rawKids := make([]rawKid, 0)
		_ = tx.Query("SELECT id, name, avatar_idx, LENGTH(avatar_data) > 0, avatar_updated_at, username, password_hash, pin, xp, coupons, age, quiz_difficulty, COALESCE(discover_modules, ''), COALESCE(max_owned_groups, 3), COALESCE(health_metrics, ''), COALESCE(pet_chat_enabled, 1), COALESCE(pet_chat_nudge_after, 4), COALESCE(pet_chat_sleep_start, '21:00'), COALESCE(pet_chat_count_date, ''), COALESCE(pet_chat_count_today, 0) FROM children WHERE family_id = ? ORDER BY created_at ASC", func(r SQLiteRow) error {
			streakToday := 0
			if r.String(18) == todayStr && r.Int(19) > 0 {
				streakToday = r.Int(19)
			}
			rawKids = append(rawKids, rawKid{
				id: r.String(0), name: r.String(1), avatarIdx: clampAvatarIdx(r.Int(2)),
				hasAvatarData: r.Int(3) != 0, avatarUpdatedAt: r.Int64(4),
				username: r.String(5), passHash: r.String(6), pin: r.String(7),
				xp: r.Int(8), coupons: r.Int(9),
				age: NormalizeAge(r.Int(10)), quizDiff: NormalizeDifficulty(r.String(11)),
				discoverRaw: r.String(12), maxOwnedGroups: NormalizeMaxOwnedGroups(r.Int(13)),
				healthRaw:         r.String(14),
				petChatEnabled:    r.Int(15) != 0,
				petChatNudgeAfter: NormalizePetChatNudgeAfter(r.Int(16)),
				petChatSleepStart: NormalizePetChatSleepStart(r.String(17)),
				petChatStreak:     streakToday,
			})
			return nil
		}, familyID)

		childrenEnriched := make([]map[string]any, 0, len(rawKids))
		for _, c := range rawKids {
			myTasks, _ := s.getTasksForChildLocked(tx, familyID, c.id, todayStr)
			todayCounts := make(map[string]int)
			_ = tx.Query("SELECT task_id FROM checkin_logs WHERE child_id = ? AND checkin_date = ? AND COALESCE(log_type, 'checkin') = 'checkin'", func(r SQLiteRow) error {
				tid := r.String(0)
				if tid != "" {
					todayCounts[tid]++
				}
				return nil
			}, c.id, todayStr)
			todayDone := computeTodayDoneIDs(myTasks, todayCounts)

			recentLogs := make([]CheckinLogDTO, 0)
			_ = tx.Query("SELECT id, task_id, task_label, pts, actual_count, actual_duration, LENGTH(photo_data) > 0, checkin_date, created_at FROM checkin_logs WHERE child_id = ? ORDER BY created_at DESC LIMIT 12", func(r SQLiteRow) error {
				id := r.String(0)
				hasPhoto := r.Int(6) != 0
				photoURL := ""
				if hasPhoto {
					photoURL = "/api/checkin-photo/" + id
				}
				recentLogs = append(recentLogs, CheckinLogDTO{
					ID: id, TaskID: r.String(1), TaskLabel: r.String(2), Pts: r.Int(3),
					ActualCount: r.NullableInt(4), ActualDuration: r.NullableInt(5),
					HasPhoto: hasPhoto, PhotoURL: photoURL,
					CheckinDate: r.String(7), CreatedAt: r.Int64(8),
				})
				return nil
			}, c.id)

			var totalDays int
			_ = tx.QueryRow("SELECT COUNT(DISTINCT checkin_date) FROM checkin_logs WHERE child_id = ?", func(r SQLiteRow) error {
				totalDays = r.Int(0)
				return nil
			}, c.id)
			pets, activePet := s.listChildPetsLocked(tx, familyID, c.id, c.name)
			petName := ""
			activePetID := ""
			petHealth := "normal"
			healProg := 0
			activePetXP := 0
			petLv := 0
			var activeSp *string
			needsStarter := true
			if activePet != nil {
				petName = activePet.PetName
				activePetID = activePet.ID
				petHealth = activePet.PetHealth
				healProg = activePet.HealProgress
				activePetXP = activePet.XP
				petLv = LevelForXP(activePet.XP)
				sp := activePet.SpeciesID
				activeSp = &sp
				needsStarter = false
			}

			childrenEnriched = append(childrenEnriched, map[string]any{
				"id":                   c.id,
				"name":                 c.name,
				"avatar_idx":           c.avatarIdx,
				"avatar_url":           avatarURL("child", c.id, c.hasAvatarData, c.avatarUpdatedAt),
				"username":             c.username,
				"has_password":         c.passHash != "",
				"has_pin":              c.pin != "",
				"pet_name":             petName,
				"active_pet_id":        activePetID,
				"needs_starter_pet":    needsStarter,
				"pets":                 pets,
				"xp":                   c.xp,
				"active_pet_xp":        activePetXP,
				"level":                petLv,
				"coupons":              c.coupons,
				"pet_health":           petHealth,
				"heal_progress":        healProg,
				"heal_target":          healTargetForHealth(petHealth),
				"age":                  c.age,
				"quiz_difficulty":      c.quizDiff,
				"discover_modules":     parseDiscoverModulesJSON(c.discoverRaw),
				"health_metrics":       parseChildHealthMetricsJSON(c.healthRaw),
				"max_owned_groups":     c.maxOwnedGroups,
				"pet_chat_enabled":     c.petChatEnabled,
				"pet_chat_nudge_after": c.petChatNudgeAfter,
				"pet_chat_sleep_start": c.petChatSleepStart,
				"pet_chat_streak":      c.petChatStreak,
				"active_companion":     activeSp,
				"tasks":                myTasks,
				"today_done_ids":       todayDone,
				"today_task_counts":    todayCounts,
				"recent_logs":          recentLogs,
				"total_days":           totalDays,
				"owned_count":          len(pets),
			})
		}

		tasks, err := s.getFamilyTasksWithAssignmentsLocked(tx, familyID)
		if err != nil {
			return err
		}

		catalog := make([]Species, 0, len(BuiltinSpecies)+8)
		catalog = append(catalog, BuiltinSpecies...)
		_ = tx.Query("SELECT id, family_id, name, color, ear, acc, tail, mouth, base, hint, target_child_id, added_at FROM custom_species WHERE family_id = ? ORDER BY added_at ASC", func(r SQLiteRow) error {
			catalog = append(catalog, Species{
				ID: r.String(0), FamilyID: r.String(1), Name: r.String(2), Color: r.String(3),
				Ear: r.String(4), Acc: r.String(5), Tail: r.String(6), Mouth: r.String(7),
				Base: r.String(8), Hint: r.String(9), TargetChildID: r.NullableString(10), AddedAt: r.Int64(11),
			})
			return nil
		}, familyID)

		grants := make([]map[string]any, 0)
		_ = tx.Query(`
			SELECT eg.id, eg.family_id, eg.child_id, eg.parent_id, eg.amount, eg.reason, eg.created_at,
			       c.name AS child_name, p.display_name AS parent_name
			FROM egg_grants eg
			JOIN children c ON c.id = eg.child_id
			JOIN parents p ON p.id = eg.parent_id
			WHERE eg.family_id = ?
			ORDER BY eg.created_at DESC
			LIMIT 20
		`, func(r SQLiteRow) error {
			grants = append(grants, map[string]any{
				"id":          r.String(0),
				"family_id":   r.String(1),
				"child_id":    r.String(2),
				"parent_id":   r.String(3),
				"amount":      r.Int(4),
				"reason":      r.String(5),
				"created_at":  r.Int64(6),
				"child_name":  r.String(7),
				"parent_name": r.String(8),
			})
			return nil
		}, familyID)

		var unreadChildLetters int
		_ = tx.QueryRow(
			"SELECT COUNT(*) FROM family_letters WHERE family_id = ? AND sender_role = 'child' AND is_read = 0",
			func(r SQLiteRow) error {
				unreadChildLetters = r.Int(0)
				return nil
			}, familyID,
		)

		familyChallenges, err := s.listFamilyChallengesLocked(tx, familyID, todayStr)
		if err != nil {
			return err
		}

		petAlerts := make([]PetChatAlertDTO, 0)
		_ = tx.Query(`
			SELECT a.id, a.child_id, COALESCE(c.name, '小朋友'), a.severity, a.reason, a.suggestion, a.created_at
			FROM pet_chat_alerts a
			LEFT JOIN children c ON c.id = a.child_id
			WHERE a.family_id = ? AND a.is_read = 0
			ORDER BY a.created_at DESC
			LIMIT 15
		`, func(r SQLiteRow) error {
			petAlerts = append(petAlerts, PetChatAlertDTO{
				ID:         r.String(0),
				ChildID:    r.String(1),
				ChildName:  r.String(2),
				Severity:   r.String(3),
				Reason:     r.String(4),
				Suggestion: r.String(5),
				CreatedAt:  r.Int64(6),
			})
			return nil
		}, familyID)

		out = map[string]any{
			"today":                todayStr,
			"family":               fam,
			"parent":               parent,
			"parents":              parents,
			"children":             childrenEnriched,
			"tasks":                tasks,
			"challenges":           familyChallenges,
			"catalog":              catalog,
			"egg_grants":           grants,
			"unread_child_letters": unreadChildLetters,
			"pet_chat_alerts":      petAlerts,
		}
		return nil
	})
	return out, err
}

type UpdateParentInput struct {
	Username        *string
	DisplayName     *string
	Password        *string
	AvatarIdx       *int
	AvatarData      *string
	CanManageTasks  *bool
	CanManageFamily *bool
	HealthRole      *string
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Store) AddParent(familyID, operatorParentID, username, displayName, password string, avatarIdx int, canManageTasksIn, canManageFamilyIn *bool, healthRole string) (*ParentDTO, error) {
	cleanUser := strings.ToLower(strings.TrimSpace(username))
	if len([]rune(cleanUser)) < 3 {
		return nil, errors.New("账号至少 3 个字符")
	}
	if len(password) < 4 {
		return nil, errors.New("密码至少 4 位")
	}
	disp := strings.TrimSpace(displayName)
	if disp == "" {
		disp = cleanUser
	}
	disp = truncateRunes(disp, 16)
	avIdx := clampAvatarIdx(avatarIdx)
	role := NormalizeParentHealthRole(healthRole)
	canTasks := role != "viewer"
	canFamily := role != "viewer"
	if canManageTasksIn != nil {
		canTasks = *canManageTasksIn
	}
	if canManageFamilyIn != nil {
		canFamily = *canManageFamilyIn
	}
	var out *ParentDTO
	err := s.db.WithTx(func(tx *Tx) error {
		if operatorParentID != "" {
			if !s.getParentPermissionsLocked(tx, familyID, operatorParentID).IsOwner {
				return fmt.Errorf("%w: 仅创建家庭的初始家长可添加家人账号与配置权限", ErrForbidden)
			}
		}
		var dup string
		if e := tx.QueryRow("SELECT id FROM parents WHERE username = ?", func(r SQLiteRow) error {
			dup = r.String(0)
			return nil
		}, cleanUser); e == nil && dup != "" {
			return errors.New("该家长账号已被注册")
		}
		id := GenID("par_")
		ts := nowMs()
		if _, err := tx.Exec(
			"INSERT INTO parents (id, family_id, username, display_name, password_hash, password_plain, avatar_idx, health_role, is_owner, can_manage_tasks, can_manage_family, friend_code, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?)",
			id, familyID, cleanUser, disp, HashPassword(password), password, avIdx, role, boolToInt(canTasks), boolToInt(canFamily), s.uniqueFriendCodeLocked(tx), ts,
		); err != nil {
			return err
		}
		out = &ParentDTO{
			ID: id, Username: cleanUser, DisplayName: disp, AvatarIdx: avIdx,
			IsOwner: false, CanManageTasks: canTasks, CanManageFamily: canFamily, HealthRole: role, CreatedAt: ts,
		}
		return nil
	})
	return out, err
}

func (s *Store) UpdateParent(familyID, operatorParentID, parentID string, in UpdateParentInput) (*ParentDTO, error) {
	var cleanData string
	var setData bool
	if in.AvatarData != nil {
		var err error
		cleanData, err = sanitizeAvatarData(*in.AvatarData)
		if err != nil {
			return nil, err
		}
		setData = true
	}
	var out *ParentDTO
	err := s.db.WithTx(func(tx *Tx) error {
		opPerms := s.getParentPermissionsLocked(tx, familyID, operatorParentID)
		if !opPerms.IsOwner && parentID != operatorParentID {
			return fmt.Errorf("%w: 仅创建家庭的初始家长可修改其他家庭家长档案与权限", ErrForbidden)
		}
		var curUser, curDisp, curHash, curPlain, curData, curRole string
		var curIdx int
		var curIsOwner, curCanTasks, curCanFamily bool
		var updatedAt, createdAt int64
		if err := tx.QueryRow(
			"SELECT username, display_name, password_hash, password_plain, avatar_idx, avatar_data, avatar_updated_at, COALESCE(health_role, 'editor'), COALESCE(is_owner, 0), COALESCE(can_manage_tasks, 1), COALESCE(can_manage_family, 1), created_at FROM parents WHERE id = ? AND family_id = ?",
			func(r SQLiteRow) error {
				curUser = r.String(0)
				curDisp = r.String(1)
				curHash = r.String(2)
				curPlain = r.String(3)
				curIdx = clampAvatarIdx(r.Int(4))
				curData = r.String(5)
				updatedAt = r.Int64(6)
				curRole = NormalizeParentHealthRole(r.String(7))
				curIsOwner = r.Int(8) != 0
				curCanTasks = curIsOwner || r.Int(9) != 0
				curCanFamily = curIsOwner || r.Int(10) != 0
				createdAt = r.Int64(11)
				return nil
			}, parentID, familyID,
		); err != nil {
			return ErrNotFound
		}
		wantsPermChange := (in.HealthRole != nil && NormalizeParentHealthRole(*in.HealthRole) != curRole) ||
			(in.CanManageTasks != nil && *in.CanManageTasks != curCanTasks) ||
			(in.CanManageFamily != nil && *in.CanManageFamily != curCanFamily)
		if wantsPermChange {
			if !opPerms.IsOwner {
				return fmt.Errorf("%w: 仅创建家庭的初始家长可调整「任务/家庭」使能与健康权限", ErrForbidden)
			}
			if curIsOwner {
				return errors.New("创建家庭的初始家长须保留全部「任务」「家庭」与「健康」管理权限")
			}
		}
		if in.HealthRole != nil {
			curRole = NormalizeParentHealthRole(*in.HealthRole)
		}
		if in.CanManageTasks != nil {
			curCanTasks = *in.CanManageTasks
		}
		if in.CanManageFamily != nil {
			curCanFamily = *in.CanManageFamily
		}
		if in.Username != nil {
			u := strings.ToLower(strings.TrimSpace(*in.Username))
			if len([]rune(u)) < 3 {
				return errors.New("家长账号至少 3 个字符")
			}
			var dup string
			if e := tx.QueryRow("SELECT id FROM parents WHERE username = ? AND id != ?", func(r SQLiteRow) error {
				dup = r.String(0)
				return nil
			}, u, parentID); e == nil && dup != "" {
				return errors.New("该家长账号已被占用")
			}
			curUser = u
		}
		if in.DisplayName != nil {
			if d := truncateRunes(strings.TrimSpace(*in.DisplayName), 16); d != "" {
				curDisp = d
			}
		}
		if in.Password != nil && *in.Password != "" {
			if len(*in.Password) < 4 {
				return errors.New("密码至少 4 位")
			}
			curHash = HashPassword(*in.Password)
			curPlain = *in.Password
		}
		if in.AvatarIdx != nil {
			curIdx = clampAvatarIdx(*in.AvatarIdx)
			if !setData || cleanData == "" {
				curData = ""
				updatedAt = nowMs()
			}
		}
		if setData {
			curData = cleanData
			updatedAt = nowMs()
		}
		if _, err := tx.Exec(
			"UPDATE parents SET username = ?, display_name = ?, password_hash = ?, password_plain = ?, avatar_idx = ?, avatar_data = ?, avatar_updated_at = ?, health_role = ?, can_manage_tasks = ?, can_manage_family = ? WHERE id = ? AND family_id = ?",
			curUser, curDisp, curHash, curPlain, curIdx, curData, updatedAt, curRole, boolToInt(curCanTasks), boolToInt(curCanFamily), parentID, familyID,
		); err != nil {
			return err
		}
		out = &ParentDTO{
			ID:              parentID,
			Username:        curUser,
			DisplayName:     curDisp,
			AvatarIdx:       curIdx,
			AvatarURL:       avatarURL("parent", parentID, curData != "", updatedAt),
			IsOwner:         curIsOwner,
			CanManageTasks:  curCanTasks,
			CanManageFamily: curCanFamily,
			HealthRole:      curRole,
			CreatedAt:       createdAt,
		}
		return nil
	})
	return out, err
}

func (s *Store) DeleteParent(familyID, operatorParentID, targetParentID string) error {
	if operatorParentID == targetParentID {
		return errors.New("不能移除当前正在登录的家长账号")
	}
	return s.db.WithTx(func(tx *Tx) error {
		if !s.getParentPermissionsLocked(tx, familyID, operatorParentID).IsOwner {
			return fmt.Errorf("%w: 仅创建家庭的初始家长可移除其他家长账号", ErrForbidden)
		}
		var exists int
		var targetOwner int
		if err := tx.QueryRow("SELECT 1, COALESCE(is_owner, 0) FROM parents WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			exists = r.Int(0)
			targetOwner = r.Int(1)
			return nil
		}, targetParentID, familyID); err != nil || exists == 0 {
			return ErrNotFound
		}
		if targetOwner != 0 {
			return errors.New("不能移除创建家庭的初始家长")
		}
		var cnt int
		_ = tx.QueryRow("SELECT COUNT(*) FROM parents WHERE family_id = ?", func(r SQLiteRow) error {
			cnt = r.Int(0)
			return nil
		}, familyID)
		if cnt <= 1 {
			return errors.New("每个家庭至少保留 1 位家长")
		}
		_, err := tx.Exec("DELETE FROM parents WHERE id = ? AND family_id = ?", targetParentID, familyID)
		return err
	})
}

func (s *Store) GetChildQuizProfile(familyID, childID string) (int, string) {
	age := 7
	diff := "normal"
	_ = s.db.WithLock(func(tx *Tx) error {
		return tx.QueryRow(
			"SELECT age, quiz_difficulty FROM children WHERE id = ? AND family_id = ?",
			func(r SQLiteRow) error {
				age = NormalizeAge(r.Int(0))
				diff = NormalizeDifficulty(r.String(1))
				return nil
			}, childID, familyID,
		)
	})
	return age, diff
}

func (s *Store) CreateChild(familyID, name string, avatarIdx int, pin, username, password string, age int, quizDiff string) (map[string]any, error) {
	cleanName := truncateRunes(strings.TrimSpace(name), 12)
	if cleanName == "" {
		return nil, errors.New("请输入孩子昵称")
	}
	normAge := NormalizeAge(age)
	normDiff := NormalizeDifficulty(quizDiff)
	cleanPin := truncateRunes(strings.TrimSpace(pin), 6)
	cleanUser, err := normalizeChildUsername(username)
	if err != nil {
		return nil, err
	}
	if cleanUser != "" {
		if len(password) < 4 {
			return nil, errors.New("孩子登录密码至少 4 位")
		}
	} else if password != "" {
		return nil, errors.New("请先填写孩子登录账号")
	}
	var res map[string]any
	err = s.db.WithTx(func(tx *Tx) error {
		if cleanUser != "" {
			var dup string
			if e := tx.QueryRow("SELECT id FROM children WHERE username = ?", func(r SQLiteRow) error {
				dup = r.String(0)
				return nil
			}, cleanUser); e == nil && dup != "" {
				return errors.New("该孩子登录账号已被占用，请换一个")
			}
		}
		id := GenID("kid_")
		passHash := ""
		passPlain := ""
		if cleanUser != "" {
			passHash = HashPassword(password)
			passPlain = password
		}
		if _, err := tx.Exec(
			"INSERT INTO children (id, family_id, name, avatar_idx, username, password_hash, password_plain, pin, xp, coupons, age, quiz_difficulty, friend_code, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, 0, ?, ?, ?, ?)",
			id, familyID, cleanName, clampAvatarIdx(avatarIdx), cleanUser, passHash, passPlain, cleanPin, normAge, normDiff, s.uniqueFriendCodeLocked(tx), nowMs(),
		); err != nil {
			return err
		}
		res = map[string]any{"id": id, "name": cleanName, "username": cleanUser, "age": normAge, "quiz_difficulty": normDiff, "discover_modules": append([]string(nil), DefaultDiscoverModules...), "health_metrics": append([]string(nil), DefaultChildHealthMetrics...), "max_owned_groups": DefaultMaxOwnedGroups, "pet_chat_enabled": true, "pet_chat_nudge_after": DefaultPetChatNudgeAfter, "pet_chat_sleep_start": DefaultPetChatSleepStart, "pet_chat_streak": 0}
		return nil
	})
	return res, err
}

type UpdateChildInput struct {
	Name              *string   `json:"name"`
	AvatarIdx         *int      `json:"avatar_idx"`
	AvatarData        *string   `json:"avatar_data"`
	Pin               *string   `json:"pin"`
	PetID             *string   `json:"pet_id"`
	PetName           *string   `json:"pet_name"`
	Username          *string   `json:"username"`
	Password          *string   `json:"password"`
	Age               *int      `json:"age"`
	QuizDifficulty    *string   `json:"quiz_difficulty"`
	DiscoverModules   *[]string `json:"discover_modules"`
	HealthMetrics     *[]string `json:"health_metrics"`
	MaxOwnedGroups    *int      `json:"max_owned_groups"`
	PetChatEnabled    *bool     `json:"pet_chat_enabled"`
	PetChatNudgeAfter *int      `json:"pet_chat_nudge_after"`
	PetChatSleepStart *string   `json:"pet_chat_sleep_start"`
	XP                *int      `json:"xp"`
	Coupons           *int      `json:"coupons"`
}

func (s *Store) updateChildLocked(tx *Tx, familyID, childID string, in UpdateChildInput) (map[string]any, error) {
	var curName, curUser, curPassHash, curPassPlain, curPin, curAvatarData, curDiff, curDiscoverRaw, curHealthRaw, curPetChatSleepStart string
	var curAvatar, curAge, curMaxGroups, curPetChatNudgeAfter int
	var curAvatarUpdated int64
	var curPetChatEnabled bool
	if err := tx.QueryRow("SELECT name, avatar_idx, avatar_data, avatar_updated_at, username, password_hash, password_plain, pin, age, quiz_difficulty, COALESCE(discover_modules, ''), COALESCE(max_owned_groups, 3), COALESCE(health_metrics, ''), COALESCE(pet_chat_enabled, 1), COALESCE(pet_chat_nudge_after, 4), COALESCE(pet_chat_sleep_start, '21:00') FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
		curName = r.String(0)
		curAvatar = clampAvatarIdx(r.Int(1))
		curAvatarData = r.String(2)
		curAvatarUpdated = r.Int64(3)
		curUser = r.String(4)
		curPassHash = r.String(5)
		curPassPlain = r.String(6)
		curPin = r.String(7)
		curAge = NormalizeAge(r.Int(8))
		curDiff = NormalizeDifficulty(r.String(9))
		curDiscoverRaw = r.String(10)
		curMaxGroups = NormalizeMaxOwnedGroups(r.Int(11))
		curHealthRaw = r.String(12)
		curPetChatEnabled = r.Int(13) != 0
		curPetChatNudgeAfter = NormalizePetChatNudgeAfter(r.Int(14))
		curPetChatSleepStart = NormalizePetChatSleepStart(r.String(15))
		return nil
	}, childID, familyID); err != nil {
		return nil, ErrNotFound
	}

	nameChanged := false
	if in.Name != nil {
		if n := truncateRunes(strings.TrimSpace(*in.Name), 12); n != "" && n != curName {
			curName = n
			nameChanged = true
		}
	}
	if in.AvatarIdx != nil {
		curAvatar = clampAvatarIdx(*in.AvatarIdx)
		if in.AvatarData == nil || strings.TrimSpace(*in.AvatarData) == "" {
			curAvatarData = ""
			curAvatarUpdated = nowMs()
		}
	}
	if in.AvatarData != nil {
		cleanData, err := sanitizeAvatarData(*in.AvatarData)
		if err != nil {
			return nil, err
		}
		curAvatarData = cleanData
		curAvatarUpdated = nowMs()
	}
	if in.Pin != nil {
		curPin = truncateRunes(strings.TrimSpace(*in.Pin), 6)
	}
	if nameChanged {
		pets, _ := s.listChildPetsLocked(tx, familyID, childID, curName)
		for _, p := range pets {
			if !p.IsCustomName {
				defName := formatDefaultPetName(curName, s.speciesNameLocked(tx, familyID, p.SpeciesID), 1)
				_, _ = tx.Exec("UPDATE child_pets SET pet_name = ? WHERE id = ? AND child_id = ?", defName, p.ID, childID)
			}
		}
	}
	if in.PetName != nil {
		targetPetID := ""
		if in.PetID != nil {
			targetPetID = strings.TrimSpace(*in.PetID)
		}
		if _, err := s.updateChildPetNameLocked(tx, familyID, childID, curName, targetPetID, *in.PetName); err != nil {
			return nil, err
		}
	}
	if in.Username != nil {
		u, err := normalizeChildUsername(*in.Username)
		if err != nil {
			return nil, err
		}
		curUser = u
		if curUser != "" {
			var dup string
			if e := tx.QueryRow("SELECT id FROM children WHERE username = ? AND id != ?", func(r SQLiteRow) error {
				dup = r.String(0)
				return nil
			}, curUser, childID); e == nil && dup != "" {
				return nil, errors.New("该孩子登录账号已被占用，请换一个")
			}
		} else {
			curPassHash = ""
			curPassPlain = ""
		}
	}
	if in.Password != nil && *in.Password != "" {
		if len(*in.Password) < 4 {
			return nil, errors.New("孩子登录密码至少 4 位")
		}
		if curUser == "" {
			return nil, errors.New("请先设置孩子登录账号")
		}
		curPassHash = HashPassword(*in.Password)
		curPassPlain = *in.Password
	} else if curUser != "" && curPassHash == "" {
		return nil, errors.New("首次设置独立登录账号时请同时设置至少 4 位密码")
	}

	if in.Age != nil {
		curAge = NormalizeAge(*in.Age)
	}
	if in.QuizDifficulty != nil {
		curDiff = NormalizeDifficulty(*in.QuizDifficulty)
	}
	if in.DiscoverModules != nil {
		curDiscoverRaw = encodeDiscoverModulesJSON(*in.DiscoverModules)
	}
	if in.HealthMetrics != nil {
		curHealthRaw = encodeChildHealthMetricsJSON(*in.HealthMetrics)
	}
	if in.MaxOwnedGroups != nil {
		curMaxGroups = NormalizeMaxOwnedGroups(*in.MaxOwnedGroups)
	}
	if in.PetChatEnabled != nil {
		curPetChatEnabled = *in.PetChatEnabled
	}
	if in.PetChatNudgeAfter != nil {
		curPetChatNudgeAfter = NormalizePetChatNudgeAfter(*in.PetChatNudgeAfter)
	}
	if in.PetChatSleepStart != nil {
		curPetChatSleepStart = NormalizePetChatSleepStart(*in.PetChatSleepStart)
	}

	if _, err := tx.Exec(
		"UPDATE children SET name = ?, avatar_idx = ?, avatar_data = ?, avatar_updated_at = ?, username = ?, password_hash = ?, password_plain = ?, pin = ?, age = ?, quiz_difficulty = ?, discover_modules = ?, health_metrics = ?, max_owned_groups = ?, pet_chat_enabled = ?, pet_chat_nudge_after = ?, pet_chat_sleep_start = ? WHERE id = ? AND family_id = ?",
		curName, curAvatar, curAvatarData, curAvatarUpdated, curUser, curPassHash, curPassPlain, curPin, curAge, curDiff, curDiscoverRaw, curHealthRaw, curMaxGroups, boolToInt(curPetChatEnabled), curPetChatNudgeAfter, curPetChatSleepStart, childID, familyID,
	); err != nil {
		return nil, err
	}
	return map[string]any{
		"id":                   childID,
		"name":                 curName,
		"avatar_idx":           curAvatar,
		"avatar_url":           avatarURL("child", childID, curAvatarData != "", curAvatarUpdated),
		"username":             curUser,
		"has_password":         curPassHash != "",
		"age":                  curAge,
		"quiz_difficulty":      curDiff,
		"discover_modules":     parseDiscoverModulesJSON(curDiscoverRaw),
		"health_metrics":       parseChildHealthMetricsJSON(curHealthRaw),
		"max_owned_groups":     curMaxGroups,
		"pet_chat_enabled":     curPetChatEnabled,
		"pet_chat_nudge_after": curPetChatNudgeAfter,
		"pet_chat_sleep_start": curPetChatSleepStart,
	}, nil
}

func (s *Store) UpdateChild(familyID, childID string, in UpdateChildInput) (map[string]any, error) {
	var out map[string]any
	err := s.db.WithTx(func(tx *Tx) error {
		var e error
		out, e = s.updateChildLocked(tx, familyID, childID, in)
		return e
	})
	return out, err
}

func (s *Store) DeleteChild(familyID, childID string) error {
	return s.db.WithTx(func(tx *Tx) error {
		var exists string
		if err := tx.QueryRow("SELECT id FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			exists = r.String(0)
			return nil
		}, childID, familyID); err != nil || exists == "" {
			return ErrNotFound
		}
		var cnt int
		_ = tx.QueryRow("SELECT COUNT(*) FROM children WHERE family_id = ?", func(r SQLiteRow) error {
			cnt = r.Int(0)
			return nil
		}, familyID)
		if cnt <= 1 {
			return errors.New("家庭至少保留 1 位孩子档案")
		}
		_, err := tx.Exec("DELETE FROM children WHERE id = ? AND family_id = ?", childID, familyID)
		return err
	})
}

type TaskInput struct {
	Emoji         *string  `json:"emoji"`
	IconURL       *string  `json:"icon_url"`
	Label         *string  `json:"label"`
	Pts           *int     `json:"pts"`
	Scope         *string  `json:"scope"`
	TaskType      *string  `json:"task_type"`
	DurationSec   *int     `json:"duration_sec"`
	TargetCount   *int     `json:"target_count"`
	MinDifficulty *string  `json:"min_difficulty"`
	TimerMode     *string  `json:"timer_mode"`
	RequirePhoto  *bool    `json:"require_photo"`
	MaxPhotos     *int     `json:"max_photos"`
	RepeatMode    *string  `json:"repeat_mode"`
	RepeatDays    *string  `json:"repeat_days"`
	DueDate       *string  `json:"due_date"`
	Enabled       *bool    `json:"enabled"`
	ChildIDs      []string `json:"childIds"`
	HasChildIDs   bool     `json:"-"`
}

func (s *Store) CreateTask(familyID string, in TaskInput) (string, error) {
	label := ""
	if in.Label != nil {
		label = strings.TrimSpace(*in.Label)
	}
	if label == "" {
		return "", errors.New("任务名称不能为空")
	}
	pts := 3
	if in.Pts != nil && *in.Pts > 0 {
		pts = clampInt(*in.Pts, 1, 50)
	}
	scope := "all"
	if in.Scope != nil && *in.Scope == "selected" {
		scope = "selected"
	}
	taskType := "normal"
	if in.TaskType != nil {
		switch *in.TaskType {
		case "rope_jump", "adventure":
			taskType = *in.TaskType
		}
	}
	duration := 60
	if in.DurationSec != nil && *in.DurationSec > 0 {
		duration = clampInt(*in.DurationSec, 10, 7200)
	}
	target := 60
	if taskType == "adventure" {
		target = 1
	}
	if in.TargetCount != nil && *in.TargetCount > 0 {
		if taskType == "adventure" {
			target = clampInt(*in.TargetCount, 1, 10)
		} else {
			target = clampInt(*in.TargetCount, 1, 500)
		}
	}
	minDiff := "any"
	if in.MinDifficulty != nil {
		minDiff = NormalizeMinDifficulty(*in.MinDifficulty)
	}
	timerMode := "none"
	if in.TimerMode != nil && (*in.TimerMode == "countdown" || *in.TimerMode == "countup") {
		timerMode = *in.TimerMode
	}
	requirePhoto := 0
	if in.RequirePhoto != nil && *in.RequirePhoto {
		requirePhoto = 1
	}
	maxPhotos := 1
	if in.MaxPhotos != nil {
		maxPhotos = *in.MaxPhotos
	}
	maxPhotos = NormalizeTaskMaxPhotos(requirePhoto != 0, maxPhotos)
	repeatMode := "daily"
	if in.RepeatMode != nil && (*in.RepeatMode == "once" || *in.RepeatMode == "weekly" || *in.RepeatMode == "daily") {
		repeatMode = *in.RepeatMode
	}
	repeatDays := "1,2,3,4,5,6,7"
	if in.RepeatDays != nil && strings.TrimSpace(*in.RepeatDays) != "" {
		repeatDays = strings.TrimSpace(*in.RepeatDays)
	}
	dueDate := ""
	if repeatMode == "once" {
		if in.DueDate != nil && strings.TrimSpace(*in.DueDate) != "" {
			dueDate = strings.TrimSpace(*in.DueDate)
		} else {
			dueDate = time.Now().Format("2006-01-02")
		}
	}
	emoji := "✨"
	switch taskType {
	case "rope_jump":
		emoji = "🪢"
	case "adventure":
		emoji = "⚔️"
	}
	if in.Emoji != nil && strings.TrimSpace(*in.Emoji) != "" {
		emoji = strings.TrimSpace(*in.Emoji)
	}
	iconURL := ""
	if in.IconURL != nil {
		iconURL = strings.TrimSpace(*in.IconURL)
	}
	assigned := make([]string, 0)
	for _, cid := range in.ChildIDs {
		if cid != "" {
			assigned = append(assigned, cid)
		}
	}
	if scope == "selected" && len(assigned) == 0 {
		return "", errors.New("指定任务请至少选择 1 位孩子")
	}

	var id string
	err := s.db.WithTx(func(tx *Tx) error {
		id = GenID("tsk_")
		var maxOrder int
		_ = tx.QueryRow("SELECT COALESCE(MAX(sort_order), 0) FROM tasks WHERE family_id = ?", func(r SQLiteRow) error {
			maxOrder = r.Int(0)
			return nil
		}, familyID)
		if _, err := tx.Exec(
			"INSERT INTO tasks (id, family_id, emoji, icon_url, label, pts, scope, task_type, duration_sec, target_count, min_difficulty, timer_mode, require_photo, max_photos, repeat_mode, repeat_days, due_date, enabled, sort_order, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?)",
			id, familyID, emoji, iconURL, label, pts, scope, taskType, duration, target, minDiff, timerMode, requirePhoto, maxPhotos, repeatMode, repeatDays, dueDate, maxOrder+1, nowMs(),
		); err != nil {
			return err
		}
		if scope == "selected" {
			for _, cid := range assigned {
				var ok string
				if e := tx.QueryRow("SELECT id FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
					ok = r.String(0)
					return nil
				}, cid, familyID); e == nil && ok != "" {
					_, _ = tx.Exec("INSERT OR IGNORE INTO task_assignments (task_id, child_id) VALUES (?, ?)", id, cid)
				}
			}
		}
		return nil
	})
	return id, err
}

func (s *Store) UpdateTask(familyID, taskID string, in TaskInput) error {
	return s.db.WithTx(func(tx *Tx) error {
		var curEmoji, curIconURL, curLabel, curScope, curType, curMinDiff, curTimerMode, curRepeatMode, curRepeatDays, curDueDate string
		var curPts, curDur, curTarget, curRequirePhoto, curMaxPhotos, curEnabled int
		if err := tx.QueryRow(
			"SELECT emoji, icon_url, label, pts, scope, task_type, duration_sec, target_count, COALESCE(min_difficulty, 'any'), timer_mode, require_photo, COALESCE(max_photos, 1), repeat_mode, repeat_days, due_date, enabled FROM tasks WHERE id = ? AND family_id = ?",
			func(r SQLiteRow) error {
				curEmoji = r.String(0)
				curIconURL = r.String(1)
				curLabel = r.String(2)
				curPts = r.Int(3)
				curScope = r.String(4)
				curType = r.String(5)
				curDur = r.Int(6)
				curTarget = r.Int(7)
				curMinDiff = NormalizeMinDifficulty(r.String(8))
				curTimerMode = r.String(9)
				curRequirePhoto = r.Int(10)
				curMaxPhotos = r.Int(11)
				curRepeatMode = r.String(12)
				curRepeatDays = r.String(13)
				curDueDate = r.String(14)
				curEnabled = r.Int(15)
				return nil
			}, taskID, familyID,
		); err != nil {
			return errors.New("任务不存在")
		}
		if in.Label != nil {
			curLabel = strings.TrimSpace(*in.Label)
			if curLabel == "" {
				return errors.New("任务名称不能为空")
			}
		}
		if in.Pts != nil && *in.Pts > 0 {
			curPts = clampInt(*in.Pts, 1, 50)
		}
		if in.Scope != nil {
			if *in.Scope == "selected" {
				curScope = "selected"
			} else {
				curScope = "all"
			}
		}
		if in.TaskType != nil {
			switch *in.TaskType {
			case "rope_jump", "adventure":
				curType = *in.TaskType
			default:
				curType = "normal"
			}
		}
		if in.MinDifficulty != nil {
			curMinDiff = NormalizeMinDifficulty(*in.MinDifficulty)
		}
		if in.DurationSec != nil && *in.DurationSec > 0 {
			curDur = clampInt(*in.DurationSec, 10, 7200)
		}
		if in.TargetCount != nil && *in.TargetCount > 0 {
			if curType == "adventure" {
				curTarget = clampInt(*in.TargetCount, 1, 10)
			} else {
				curTarget = clampInt(*in.TargetCount, 1, 500)
			}
		}
		if in.TimerMode != nil {
			if *in.TimerMode == "countdown" || *in.TimerMode == "countup" {
				curTimerMode = *in.TimerMode
			} else {
				curTimerMode = "none"
			}
		}
		if in.RequirePhoto != nil {
			if *in.RequirePhoto {
				curRequirePhoto = 1
			} else {
				curRequirePhoto = 0
			}
		}
		if in.MaxPhotos != nil {
			curMaxPhotos = *in.MaxPhotos
		}
		curMaxPhotos = NormalizeTaskMaxPhotos(curRequirePhoto != 0, curMaxPhotos)
		if in.RepeatMode != nil && (*in.RepeatMode == "once" || *in.RepeatMode == "weekly" || *in.RepeatMode == "daily") {
			curRepeatMode = *in.RepeatMode
		}
		if in.RepeatDays != nil {
			curRepeatDays = strings.TrimSpace(*in.RepeatDays)
		}
		if in.DueDate != nil {
			curDueDate = strings.TrimSpace(*in.DueDate)
		}
		if curRepeatMode == "once" && curDueDate == "" {
			curDueDate = time.Now().Format("2006-01-02")
		}
		if in.Enabled != nil {
			if *in.Enabled {
				curEnabled = 1
			} else {
				curEnabled = 0
			}
		}
		if in.Emoji != nil {
			e := strings.TrimSpace(*in.Emoji)
			if e == "" {
				e = "✨"
			}
			curEmoji = e
		}
		if in.IconURL != nil {
			curIconURL = strings.TrimSpace(*in.IconURL)
		}
		if _, err := tx.Exec(
			"UPDATE tasks SET emoji = ?, icon_url = ?, label = ?, pts = ?, scope = ?, task_type = ?, duration_sec = ?, target_count = ?, min_difficulty = ?, timer_mode = ?, require_photo = ?, max_photos = ?, repeat_mode = ?, repeat_days = ?, due_date = ?, enabled = ? WHERE id = ? AND family_id = ?",
			curEmoji, curIconURL, curLabel, curPts, curScope, curType, curDur, curTarget, curMinDiff, curTimerMode, curRequirePhoto, curMaxPhotos, curRepeatMode, curRepeatDays, curDueDate, curEnabled, taskID, familyID,
		); err != nil {
			return err
		}
		if curScope == "all" {
			_, _ = tx.Exec("DELETE FROM task_assignments WHERE task_id = ?", taskID)
		} else if in.HasChildIDs {
			if len(in.ChildIDs) == 0 {
				return errors.New("指定任务请至少保留 1 位孩子")
			}
			_, _ = tx.Exec("DELETE FROM task_assignments WHERE task_id = ?", taskID)
			for _, cid := range in.ChildIDs {
				var ok string
				if e := tx.QueryRow("SELECT id FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
					ok = r.String(0)
					return nil
				}, cid, familyID); e == nil && ok != "" {
					_, _ = tx.Exec("INSERT OR IGNORE INTO task_assignments (task_id, child_id) VALUES (?, ?)", taskID, cid)
				}
			}
		}
		return nil
	})
}

func (s *Store) DeleteTask(familyID, taskID string) error {
	return s.db.WithTx(func(tx *Tx) error {
		ch, err := tx.Exec("DELETE FROM tasks WHERE id = ? AND family_id = ?", taskID, familyID)
		if err != nil {
			return err
		}
		if ch == 0 {
			return errors.New("任务不存在")
		}
		return nil
	})
}

func (s *Store) GrantEgg(familyID, parentID, childID string, amount int, reason string) (map[string]any, error) {
	amt := clampInt(amount, 1, 10)
	if amount <= 0 {
		amt = 1
	}
	if strings.TrimSpace(reason) == "" {
		reason = "25积分兑换确认"
	}
	var out map[string]any
	err := s.db.WithTx(func(tx *Tx) error {
		var name string
		var coupons int
		if err := tx.QueryRow("SELECT name, coupons FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			name = r.String(0)
			coupons = r.Int(1)
			return nil
		}, childID, familyID); err != nil {
			return errors.New("孩子档案不存在")
		}
		if _, err := tx.Exec("UPDATE children SET coupons = coupons + ? WHERE id = ?", amt, childID); err != nil {
			return err
		}
		if _, err := tx.Exec(
			"INSERT INTO egg_grants (id, family_id, child_id, parent_id, amount, reason, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
			GenID("egg_"), familyID, childID, parentID, amt, reason, nowMs(),
		); err != nil {
			return err
		}
		out = map[string]any{"childName": name, "coupons": coupons + amt}
		return nil
	})
	return out, err
}

func (s *Store) CreateCustomSpecies(familyID string, sp Species) (map[string]any, error) {
	name := truncateRunes(strings.TrimSpace(sp.Name), 10)
	if name == "" {
		return nil, errors.New("请填写伙伴名字")
	}
	defStr := func(v, d string) string {
		if strings.TrimSpace(v) == "" {
			return d
		}
		return v
	}
	var out map[string]any
	err := s.db.WithTx(func(tx *Tx) error {
		if sp.TargetChildID != nil && *sp.TargetChildID != "" {
			var ok string
			if e := tx.QueryRow("SELECT id FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
				ok = r.String(0)
				return nil
			}, *sp.TargetChildID, familyID); e != nil || ok == "" {
				return errors.New("指定的孩子不存在")
			}
		} else {
			sp.TargetChildID = nil
		}
		id := GenID("sp_")
		if _, err := tx.Exec(
			"INSERT INTO custom_species (id, family_id, name, color, ear, acc, tail, mouth, base, hint, target_child_id, added_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			id, familyID, name,
			defStr(sp.Color, "#7fa8c9"), defStr(sp.Ear, "round"), defStr(sp.Acc, "none"),
			defStr(sp.Tail, "puff"), defStr(sp.Mouth, "smile"), defStr(sp.Base, "grass"),
			truncateRunes(strings.TrimSpace(sp.Hint), 20), sp.TargetChildID, nowMs(),
		); err != nil {
			return err
		}
		out = map[string]any{"id": id, "name": name}
		return nil
	})
	return out, err
}

func (s *Store) DeleteCustomSpecies(familyID, speciesID string) error {
	return s.db.WithTx(func(tx *Tx) error {
		ch, err := tx.Exec("DELETE FROM custom_species WHERE id = ? AND family_id = ?", speciesID, familyID)
		if err != nil {
			return err
		}
		if ch == 0 {
			return ErrNotFound
		}
		_, _ = tx.Exec("DELETE FROM child_owned_species WHERE species_id = ?", speciesID)
		_, _ = tx.Exec("DELETE FROM child_pets WHERE species_id = ? AND child_id IN (SELECT id FROM children WHERE family_id = ?)", speciesID, familyID)
		type famKid struct{ id, name string }
		var kids []famKid
		_ = tx.Query("SELECT id, name FROM children WHERE family_id = ?", func(r SQLiteRow) error {
			kids = append(kids, famKid{id: r.String(0), name: r.String(1)})
			return nil
		}, familyID)
		for _, k := range kids {
			_, _ = s.listChildPetsLocked(tx, familyID, k.id, k.name)
		}
		return nil
	})
}

/* ==================== Admin Operations ==================== */

func (s *Store) GetAdminByID(adminID string) *AdminDTO {
	var adm AdminDTO
	err := s.db.WithLock(func(tx *Tx) error {
		return tx.QueryRow("SELECT id, username, display_name FROM admins WHERE id = ?", func(r SQLiteRow) error {
			adm = AdminDTO{ID: r.String(0), Username: r.String(1), DisplayName: r.String(2)}
			return nil
		}, adminID)
	})
	if err != nil {
		return nil
	}
	return &adm
}

func (s *Store) GetAdminOverview(todayStr string) (map[string]any, error) {
	var out map[string]any
	err := s.db.WithLock(func(tx *Tx) error {
		families := make([]FamilyDTO, 0)
		_ = tx.Query("SELECT id, name, family_code, created_at FROM families ORDER BY created_at DESC", func(r SQLiteRow) error {
			families = append(families, FamilyDTO{ID: r.String(0), Name: r.String(1), FamilyCode: r.String(2), CreatedAt: r.Int64(3)})
			return nil
		})

		parentsByFam := make(map[string][]map[string]any)
		parentCount := 0
		_ = tx.Query("SELECT id, family_id, username, display_name, avatar_idx, LENGTH(avatar_data) > 0, avatar_updated_at, password_plain, created_at FROM parents ORDER BY created_at ASC", func(r SQLiteRow) error {
			pid := r.String(0)
			fid := r.String(1)
			parentsByFam[fid] = append(parentsByFam[fid], map[string]any{
				"id":             pid,
				"family_id":      fid,
				"username":       r.String(2),
				"display_name":   r.String(3),
				"avatar_idx":     clampAvatarIdx(r.Int(4)),
				"avatar_url":     avatarURL("parent", pid, r.Int(5) != 0, r.Int64(6)),
				"password_plain": r.String(7),
				"created_at":     r.Int64(8),
			})
			parentCount++
			return nil
		})

		todayCountMap := make(map[string]int)
		totalToday := 0
		_ = tx.Query("SELECT child_id, COUNT(*) FROM checkin_logs WHERE checkin_date = ? GROUP BY child_id", func(r SQLiteRow) error {
			c := r.Int(1)
			todayCountMap[r.String(0)] = c
			totalToday += c
			return nil
		}, todayStr)

		childrenByFam := make(map[string][]map[string]any)
		childCount := 0
		_ = tx.Query(`
			SELECT id, family_id, name, avatar_idx, LENGTH(avatar_data) > 0, avatar_updated_at, username, password_hash, password_plain, pin,
			       COALESCE((SELECT cp.pet_name FROM child_pets cp WHERE cp.child_id = children.id ORDER BY cp.is_active DESC, cp.created_at ASC LIMIT 1), ''),
			       xp, coupons, created_at,
			       COALESCE((SELECT cp.xp FROM child_pets cp WHERE cp.child_id = children.id ORDER BY cp.is_active DESC, cp.created_at ASC LIMIT 1), 0)
			FROM children ORDER BY created_at ASC
		`, func(r SQLiteRow) error {
			cid := r.String(0)
			fid := r.String(1)
			xp := r.Int(11)
			petXP := r.Int(14)
			childrenByFam[fid] = append(childrenByFam[fid], map[string]any{
				"id":             cid,
				"family_id":      fid,
				"name":           r.String(2),
				"avatar_idx":     clampAvatarIdx(r.Int(3)),
				"avatar_url":     avatarURL("child", cid, r.Int(4) != 0, r.Int64(5)),
				"username":       r.String(6),
				"has_password":   r.String(7) != "",
				"password_plain": r.String(8),
				"has_pin":        r.String(9) != "",
				"pet_name":       r.String(10),
				"xp":             xp,
				"active_pet_xp":  petXP,
				"level":          LevelForXP(petXP),
				"coupons":        r.Int(12),
				"today_checkins": todayCountMap[cid],
				"created_at":     r.Int64(13),
			})
			childCount++
			return nil
		})

		taskCountMap := make(map[string]int)
		totalTasks := 0
		_ = tx.Query("SELECT family_id, COUNT(*) FROM tasks GROUP BY family_id", func(r SQLiteRow) error {
			n := r.Int(1)
			taskCountMap[r.String(0)] = n
			totalTasks += n
			return nil
		})

		famList := make([]map[string]any, 0, len(families))
		for _, f := range families {
			ps := parentsByFam[f.ID]
			if ps == nil {
				ps = make([]map[string]any, 0)
			}
			cs := childrenByFam[f.ID]
			if cs == nil {
				cs = make([]map[string]any, 0)
			}
			famList = append(famList, map[string]any{
				"id":          f.ID,
				"name":        f.Name,
				"family_code": f.FamilyCode,
				"created_at":  f.CreatedAt,
				"task_count":  taskCountMap[f.ID],
				"parents":     ps,
				"children":    cs,
			})
		}

		out = map[string]any{
			"today": todayStr,
			"stats": map[string]any{
				"family_count":   len(families),
				"parent_count":   parentCount,
				"child_count":    childCount,
				"task_count":     totalTasks,
				"today_checkins": totalToday,
			},
			"families": famList,
		}
		return nil
	})
	return out, err
}

func (s *Store) FamilyExists(familyID string) bool {
	var ok string
	err := s.db.WithLock(func(tx *Tx) error {
		return tx.QueryRow("SELECT id FROM families WHERE id = ?", func(r SQLiteRow) error {
			ok = r.String(0)
			return nil
		}, familyID)
	})
	return err == nil && ok != ""
}

func (s *Store) AdminUpdateFamily(familyID, name string) (map[string]any, error) {
	clean := truncateRunes(strings.TrimSpace(name), 24)
	if clean == "" {
		return nil, errors.New("家庭名称不能为空")
	}
	var out map[string]any
	err := s.db.WithTx(func(tx *Tx) error {
		ch, err := tx.Exec("UPDATE families SET name = ? WHERE id = ?", clean, familyID)
		if err != nil {
			return err
		}
		if ch == 0 {
			return ErrNotFound
		}
		out = map[string]any{"id": familyID, "name": clean}
		return nil
	})
	return out, err
}

func (s *Store) AdminDeleteFamily(familyID string) error {
	return s.db.WithTx(func(tx *Tx) error {
		ch, err := tx.Exec("DELETE FROM families WHERE id = ?", familyID)
		if err != nil {
			return err
		}
		if ch == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) AdminUpdateParent(parentID string, username, displayName, password *string) (*ParentDTO, error) {
	var out *ParentDTO
	err := s.db.WithTx(func(tx *Tx) error {
		var curUser, curDisp, curHash, curPlain string
		if err := tx.QueryRow("SELECT username, display_name, password_hash, password_plain FROM parents WHERE id = ?", func(r SQLiteRow) error {
			curUser = r.String(0)
			curDisp = r.String(1)
			curHash = r.String(2)
			curPlain = r.String(3)
			return nil
		}, parentID); err != nil {
			return ErrNotFound
		}
		if username != nil {
			u := strings.ToLower(strings.TrimSpace(*username))
			if len([]rune(u)) < 3 {
				return errors.New("家长账号至少 3 个字符")
			}
			var dup string
			if e := tx.QueryRow("SELECT id FROM parents WHERE username = ? AND id != ?", func(r SQLiteRow) error {
				dup = r.String(0)
				return nil
			}, u, parentID); e == nil && dup != "" {
				return errors.New("该家长账号已被占用")
			}
			curUser = u
		}
		if displayName != nil {
			if d := truncateRunes(strings.TrimSpace(*displayName), 16); d != "" {
				curDisp = d
			}
		}
		if password != nil && *password != "" {
			if len(*password) < 4 {
				return errors.New("密码至少 4 位")
			}
			curHash = HashPassword(*password)
			curPlain = *password
		}
		if _, err := tx.Exec("UPDATE parents SET username = ?, display_name = ?, password_hash = ?, password_plain = ? WHERE id = ?", curUser, curDisp, curHash, curPlain, parentID); err != nil {
			return err
		}
		out = &ParentDTO{ID: parentID, Username: curUser, DisplayName: curDisp}
		return nil
	})
	return out, err
}

func (s *Store) AdminDeleteParent(parentID string) error {
	return s.db.WithTx(func(tx *Tx) error {
		var famID string
		if err := tx.QueryRow("SELECT family_id FROM parents WHERE id = ?", func(r SQLiteRow) error {
			famID = r.String(0)
			return nil
		}, parentID); err != nil {
			return ErrNotFound
		}
		var cnt int
		_ = tx.QueryRow("SELECT COUNT(*) FROM parents WHERE family_id = ?", func(r SQLiteRow) error {
			cnt = r.Int(0)
			return nil
		}, famID)
		if cnt <= 1 {
			return errors.New("每个家庭至少保留 1 位家长，若需清空请直接删除整个家庭")
		}
		_, err := tx.Exec("DELETE FROM parents WHERE id = ?", parentID)
		return err
	})
}

func (s *Store) AdminUpdateChild(childID string, in UpdateChildInput) (map[string]any, error) {
	var out map[string]any
	err := s.db.WithTx(func(tx *Tx) error {
		var famID string
		var curXP, curCoupons int
		if err := tx.QueryRow("SELECT family_id, xp, coupons FROM children WHERE id = ?", func(r SQLiteRow) error {
			famID = r.String(0)
			curXP = r.Int(1)
			curCoupons = r.Int(2)
			return nil
		}, childID); err != nil {
			return ErrNotFound
		}
		res, err := s.updateChildLocked(tx, famID, childID, in)
		if err != nil {
			return err
		}
		if in.XP != nil || in.Coupons != nil {
			xp := curXP
			if in.XP != nil {
				xp = *in.XP
				if xp < 0 {
					xp = 0
				}
			}
			cp := curCoupons
			if in.Coupons != nil {
				cp = *in.Coupons
				if cp < 0 {
					cp = 0
				}
			}
			if _, err := tx.Exec("UPDATE children SET xp = ?, coupons = ? WHERE id = ?", xp, cp, childID); err != nil {
				return err
			}
		}
		out = res
		return nil
	})
	return out, err
}

func (s *Store) AdminDeleteChild(childID string) error {
	return s.db.WithTx(func(tx *Tx) error {
		var famID string
		if err := tx.QueryRow("SELECT family_id FROM children WHERE id = ?", func(r SQLiteRow) error {
			famID = r.String(0)
			return nil
		}, childID); err != nil {
			return ErrNotFound
		}
		var cnt int
		_ = tx.QueryRow("SELECT COUNT(*) FROM children WHERE family_id = ?", func(r SQLiteRow) error {
			cnt = r.Int(0)
			return nil
		}, famID)
		if cnt <= 1 {
			return errors.New("每个家庭至少保留 1 位儿童档案，若需清空请直接删除整个家庭")
		}
		_, err := tx.Exec("DELETE FROM children WHERE id = ?", childID)
		return err
	})
}

/* ==================== App OTA Releases ==================== */

func scanRelease(r SQLiteRow) AppReleaseDTO {
	return AppReleaseDTO{
		ID:           r.String(0),
		Platform:     r.String(1),
		VersionCode:  r.Int(2),
		VersionName:  r.String(3),
		ReleaseNotes: r.String(4),
		ForceUpdate:  r.Int(5) != 0,
		FileName:     r.String(6),
		FileSize:     r.Int64(7),
		SHA256:       r.String(8),
		DownloadURL:  r.String(9),
		CreatedAt:    r.Int64(10),
	}
}

func (s *Store) CreateRelease(rel AppReleaseDTO) (*AppReleaseDTO, error) {
	if rel.Platform == "" {
		rel.Platform = "android"
	}
	if rel.VersionCode <= 0 {
		return nil, errors.New("版本号（versionCode）必须为正整数")
	}
	rel.VersionName = strings.TrimSpace(rel.VersionName)
	if rel.VersionName == "" {
		return nil, errors.New("请填写版本名（如 2.1.0）")
	}
	if rel.ID == "" {
		rel.ID = GenID("rel_")
	}
	if rel.DownloadURL == "" {
		rel.DownloadURL = "/api/app/download/" + rel.ID
	}
	rel.CreatedAt = nowMs()
	forceInt := 0
	if rel.ForceUpdate {
		forceInt = 1
	}
	err := s.db.WithTx(func(tx *Tx) error {
		_, err := tx.Exec(
			"INSERT INTO app_releases (id, platform, version_code, version_name, release_notes, force_update, file_name, file_size, sha256, download_url, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			rel.ID, rel.Platform, rel.VersionCode, rel.VersionName, rel.ReleaseNotes, forceInt, rel.FileName, rel.FileSize, rel.SHA256, rel.DownloadURL, rel.CreatedAt,
		)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &rel, nil
}

func (s *Store) ListReleases(platform string) ([]AppReleaseDTO, error) {
	list := make([]AppReleaseDTO, 0)
	err := s.db.WithLock(func(tx *Tx) error {
		if platform != "" {
			return tx.Query(
				"SELECT id, platform, version_code, version_name, release_notes, force_update, file_name, file_size, sha256, download_url, created_at FROM app_releases WHERE platform = ? ORDER BY version_code DESC, created_at DESC",
				func(r SQLiteRow) error {
					list = append(list, scanRelease(r))
					return nil
				}, platform,
			)
		}
		return tx.Query(
			"SELECT id, platform, version_code, version_name, release_notes, force_update, file_name, file_size, sha256, download_url, created_at FROM app_releases ORDER BY version_code DESC, created_at DESC",
			func(r SQLiteRow) error {
				list = append(list, scanRelease(r))
				return nil
			},
		)
	})
	return list, err
}

func (s *Store) GetLatestRelease(platform string) (*AppReleaseDTO, error) {
	if platform == "" {
		platform = "android"
	}
	var rel AppReleaseDTO
	err := s.db.WithLock(func(tx *Tx) error {
		return tx.QueryRow(
			"SELECT id, platform, version_code, version_name, release_notes, force_update, file_name, file_size, sha256, download_url, created_at FROM app_releases WHERE platform = ? ORDER BY version_code DESC, created_at DESC LIMIT 1",
			func(r SQLiteRow) error {
				rel = scanRelease(r)
				return nil
			}, platform,
		)
	})
	if err != nil {
		return nil, err
	}
	return &rel, nil
}

func (s *Store) GetMinForcedVersionCode(platform string) int {
	if platform == "" {
		platform = "android"
	}
	var code int
	_ = s.db.WithLock(func(tx *Tx) error {
		return tx.QueryRow(
			"SELECT COALESCE(MAX(version_code), 0) FROM app_releases WHERE platform = ? AND force_update = 1",
			func(r SQLiteRow) error {
				code = r.Int(0)
				return nil
			}, platform,
		)
	})
	return code
}

func (s *Store) GetReleaseByID(id string) (*AppReleaseDTO, error) {
	var rel AppReleaseDTO
	err := s.db.WithLock(func(tx *Tx) error {
		return tx.QueryRow(
			"SELECT id, platform, version_code, version_name, release_notes, force_update, file_name, file_size, sha256, download_url, created_at FROM app_releases WHERE id = ?",
			func(r SQLiteRow) error {
				rel = scanRelease(r)
				return nil
			}, id,
		)
	})
	if err != nil {
		return nil, err
	}
	return &rel, nil
}

func (s *Store) DeleteRelease(id string) error {
	var fileName string
	err := s.db.WithTx(func(tx *Tx) error {
		if err := tx.QueryRow("SELECT file_name FROM app_releases WHERE id = ?", func(r SQLiteRow) error {
			fileName = r.String(0)
			return nil
		}, id); err != nil {
			return ErrNotFound
		}
		_, err := tx.Exec("DELETE FROM app_releases WHERE id = ?", id)
		return err
	})
	if err != nil {
		return err
	}
	if fileName != "" && s.releasesDir != "" {
		_ = os.Remove(filepath.Join(s.releasesDir, id+".apk"))
		_ = os.Remove(filepath.Join(s.releasesDir, id+".exe"))
	}
	return nil
}

/* ==================== 批量作业创建 & 家长信箱 ==================== */

func (s *Store) BatchCreateTasks(familyID string, items []TaskInput) ([]string, error) {
	if len(items) == 0 {
		return nil, errors.New("请至少解析出 1 条有效作业任务")
	}
	if len(items) > 30 {
		return nil, errors.New("单次最多批量导入 30 条任务")
	}
	ids := make([]string, 0, len(items))
	err := s.db.WithTx(func(tx *Tx) error {
		var maxOrder int
		_ = tx.QueryRow("SELECT COALESCE(MAX(sort_order), 0) FROM tasks WHERE family_id = ?", func(r SQLiteRow) error {
			maxOrder = r.Int(0)
			return nil
		}, familyID)
		for idx, in := range items {
			label := ""
			if in.Label != nil {
				label = strings.TrimSpace(*in.Label)
			}
			if label == "" {
				continue
			}
			pts := 4
			if in.Pts != nil && *in.Pts > 0 {
				pts = clampInt(*in.Pts, 1, 50)
			}
			scope := "all"
			if in.Scope != nil && *in.Scope == "selected" {
				scope = "selected"
			}
			taskType := "normal"
			if in.TaskType != nil && *in.TaskType == "rope_jump" {
				taskType = "rope_jump"
			}
			duration := 60
			if in.DurationSec != nil && *in.DurationSec > 0 {
				duration = clampInt(*in.DurationSec, 10, 7200)
			}
			target := 60
			if in.TargetCount != nil && *in.TargetCount > 0 {
				target = clampInt(*in.TargetCount, 1, 500)
			}
			timerMode := "none"
			if in.TimerMode != nil && (*in.TimerMode == "countdown" || *in.TimerMode == "countup") {
				timerMode = *in.TimerMode
			}
			requirePhoto := 0
			if in.RequirePhoto != nil && *in.RequirePhoto {
				requirePhoto = 1
			}
			maxPhotos := 1
			if in.MaxPhotos != nil {
				maxPhotos = *in.MaxPhotos
			}
			maxPhotos = NormalizeTaskMaxPhotos(requirePhoto != 0, maxPhotos)
			repeatMode := "once"
			if in.RepeatMode != nil && (*in.RepeatMode == "once" || *in.RepeatMode == "weekly" || *in.RepeatMode == "daily") {
				repeatMode = *in.RepeatMode
			}
			repeatDays := "1,2,3,4,5,6,7"
			if in.RepeatDays != nil && strings.TrimSpace(*in.RepeatDays) != "" {
				repeatDays = strings.TrimSpace(*in.RepeatDays)
			}
			dueDate := ""
			if repeatMode == "once" {
				if in.DueDate != nil && strings.TrimSpace(*in.DueDate) != "" {
					dueDate = strings.TrimSpace(*in.DueDate)
				} else {
					dueDate = time.Now().Format("2006-01-02")
				}
			}
			emoji := "✨"
			if taskType == "rope_jump" {
				emoji = "🪢"
			}
			if in.Emoji != nil && strings.TrimSpace(*in.Emoji) != "" {
				emoji = strings.TrimSpace(*in.Emoji)
			}
			assigned := make([]string, 0)
			for _, cid := range in.ChildIDs {
				if cid != "" {
					assigned = append(assigned, cid)
				}
			}
			if scope == "selected" && len(assigned) == 0 {
				return errors.New("指定范围时请至少选择 1 位孩子")
			}

			tid := GenID("tsk_")
			if _, err := tx.Exec(
				"INSERT INTO tasks (id, family_id, emoji, icon_url, label, pts, scope, task_type, duration_sec, target_count, timer_mode, require_photo, max_photos, repeat_mode, repeat_days, due_date, enabled, sort_order, created_at) VALUES (?, ?, ?, '', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?)",
				tid, familyID, emoji, label, pts, scope, taskType, duration, target, timerMode, requirePhoto, maxPhotos, repeatMode, repeatDays, dueDate, maxOrder+idx+1, nowMs(),
			); err != nil {
				return err
			}
			if scope == "selected" {
				for _, cid := range assigned {
					var ok string
					if e := tx.QueryRow("SELECT id FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
						ok = r.String(0)
						return nil
					}, cid, familyID); e == nil && ok != "" {
						_, _ = tx.Exec("INSERT OR IGNORE INTO task_assignments (task_id, child_id) VALUES (?, ?)", tid, cid)
					}
				}
			}
			ids = append(ids, tid)
		}
		if len(ids) == 0 {
			return errors.New("未识别到有效的作业任务名称")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}

type FamilyLetterDTO struct {
	ID         string `json:"id"`
	FamilyID   string `json:"family_id"`
	ChildID    string `json:"child_id"`
	ChildName  string `json:"child_name,omitempty"`
	SenderRole string `json:"sender_role"` // parent | child
	SenderName string `json:"sender_name"`
	Stamp      string `json:"stamp"`
	Title      string `json:"title"`
	Content    string `json:"content"`
	BonusXP    int    `json:"bonus_xp"`
	IsRead     bool   `json:"is_read"`
	CreatedAt  int64  `json:"created_at"`
}

func (s *Store) ListLettersForParent(familyID, childID string) ([]FamilyLetterDTO, int) {
	list := make([]FamilyLetterDTO, 0)
	var unreadFromChild int
	_ = s.db.WithLock(func(tx *Tx) error {
		_ = tx.QueryRow(
			"SELECT COUNT(*) FROM family_letters WHERE family_id = ? AND sender_role = 'child' AND is_read = 0",
			func(r SQLiteRow) error {
				unreadFromChild = r.Int(0)
				return nil
			}, familyID,
		)
		q := `
			SELECT l.id, l.family_id, l.child_id, COALESCE(c.name, '孩子'), l.sender_role, l.sender_name, l.stamp, l.title, l.content, l.bonus_xp, l.is_read, l.created_at
			FROM family_letters l
			LEFT JOIN children c ON c.id = l.child_id
			WHERE l.family_id = ?`
		args := []any{familyID}
		if strings.TrimSpace(childID) != "" {
			q += " AND l.child_id = ?"
			args = append(args, strings.TrimSpace(childID))
		}
		q += " ORDER BY l.created_at DESC LIMIT 60"
		return tx.Query(q, func(r SQLiteRow) error {
			list = append(list, FamilyLetterDTO{
				ID:         r.String(0),
				FamilyID:   r.String(1),
				ChildID:    r.String(2),
				ChildName:  r.String(3),
				SenderRole: r.String(4),
				SenderName: r.String(5),
				Stamp:      r.String(6),
				Title:      r.String(7),
				Content:    r.String(8),
				BonusXP:    r.Int(9),
				IsRead:     r.Int(10) != 0,
				CreatedAt:  r.Int64(11),
			})
			return nil
		}, args...)
	})
	return list, unreadFromChild
}

func (s *Store) SendParentLetter(familyID, parentID, childID, stamp, title, content string, bonusXP int) ([]FamilyLetterDTO, error) {
	cleanContent := truncateRunes(strings.TrimSpace(content), 600)
	if cleanContent == "" {
		return nil, errors.New("请填写信件内容")
	}
	cleanStamp := truncateRunes(strings.TrimSpace(stamp), 8)
	if cleanStamp == "" {
		cleanStamp = "💌"
	}
	cleanTitle := truncateRunes(strings.TrimSpace(title), 40)
	if cleanTitle == "" {
		cleanTitle = "来自爸妈的一封信"
	}
	xpGift := clampInt(bonusXP, 0, 20)

	created := make([]FamilyLetterDTO, 0)
	err := s.db.WithTx(func(tx *Tx) error {
		senderName := "爸爸妈妈"
		_ = tx.QueryRow("SELECT display_name FROM parents WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			if n := strings.TrimSpace(r.String(0)); n != "" {
				senderName = n
			}
			return nil
		}, parentID, familyID)

		var targetIDs []string
		if childID == "" || childID == "all" {
			_ = tx.Query("SELECT id FROM children WHERE family_id = ? ORDER BY created_at ASC", func(r SQLiteRow) error {
				targetIDs = append(targetIDs, r.String(0))
				return nil
			}, familyID)
		} else {
			var found string
			_ = tx.QueryRow("SELECT id FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
				found = r.String(0)
				return nil
			}, childID, familyID)
			if found == "" {
				return errors.New("未找到收信的孩子档案")
			}
			targetIDs = []string{found}
		}
		if len(targetIDs) == 0 {
			return errors.New("家庭里还没有孩子档案")
		}
		now := nowMs()
		for i, cid := range targetIDs {
			lid := GenID("ltr_")
			ts := now + int64(i)
			if _, err := tx.Exec(
				"INSERT INTO family_letters (id, family_id, child_id, sender_role, sender_name, stamp, title, content, bonus_xp, is_read, created_at) VALUES (?, ?, ?, 'parent', ?, ?, ?, ?, ?, 0, ?)",
				lid, familyID, cid, senderName, cleanStamp, cleanTitle, cleanContent, xpGift, ts,
			); err != nil {
				return err
			}
			created = append(created, FamilyLetterDTO{
				ID: lid, FamilyID: familyID, ChildID: cid, SenderRole: "parent", SenderName: senderName,
				Stamp: cleanStamp, Title: cleanTitle, Content: cleanContent, BonusXP: xpGift, IsRead: false, CreatedAt: ts,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return created, nil
}

func (s *Store) MarkParentLettersRead(familyID, letterID, childID string) error {
	return s.db.WithTx(func(tx *Tx) error {
		if strings.TrimSpace(letterID) != "" {
			_, err := tx.Exec("UPDATE family_letters SET is_read = 1 WHERE id = ? AND family_id = ? AND sender_role = 'child'", letterID, familyID)
			return err
		}
		if strings.TrimSpace(childID) != "" {
			_, err := tx.Exec("UPDATE family_letters SET is_read = 1 WHERE family_id = ? AND child_id = ? AND sender_role = 'child'", familyID, childID)
			return err
		}
		_, err := tx.Exec("UPDATE family_letters SET is_read = 1 WHERE family_id = ? AND sender_role = 'child'", familyID)
		return err
	})
}

func (s *Store) DeleteFamilyLetter(familyID, letterID string) error {
	return s.db.WithTx(func(tx *Tx) error {
		_, err := tx.Exec("DELETE FROM family_letters WHERE id = ? AND family_id = ?", letterID, familyID)
		return err
	})
}

func (s *Store) ListLettersForChild(familyID, childID string) ([]FamilyLetterDTO, int) {
	list := make([]FamilyLetterDTO, 0)
	var unreadCount int
	_ = s.db.WithLock(func(tx *Tx) error {
		return tx.Query(`
			SELECT id, family_id, child_id, sender_role, sender_name, stamp, title, content, bonus_xp, is_read, created_at
			FROM family_letters
			WHERE family_id = ? AND child_id = ?
			ORDER BY created_at DESC LIMIT 60
		`, func(r SQLiteRow) error {
			dto := FamilyLetterDTO{
				ID:         r.String(0),
				FamilyID:   r.String(1),
				ChildID:    r.String(2),
				SenderRole: r.String(3),
				SenderName: r.String(4),
				Stamp:      r.String(5),
				Title:      r.String(6),
				Content:    r.String(7),
				BonusXP:    r.Int(8),
				IsRead:     r.Int(9) != 0,
				CreatedAt:  r.Int64(10),
			}
			if dto.SenderRole == "parent" && !dto.IsRead {
				unreadCount++
			}
			list = append(list, dto)
			return nil
		}, familyID, childID)
	})
	return list, unreadCount
}

func (s *Store) SendChildLetter(familyID, childID, stamp, title, content string) (*FamilyLetterDTO, error) {
	cleanContent := truncateRunes(strings.TrimSpace(content), 600)
	if cleanContent == "" {
		return nil, errors.New("写一点想对爸爸妈妈说的话吧~")
	}
	cleanStamp := truncateRunes(strings.TrimSpace(stamp), 8)
	if cleanStamp == "" {
		cleanStamp = "🌟"
	}
	cleanTitle := truncateRunes(strings.TrimSpace(title), 40)
	if cleanTitle == "" {
		cleanTitle = "给爸爸妈妈的小信"
	}

	var dto *FamilyLetterDTO
	err := s.db.WithTx(func(tx *Tx) error {
		senderName := "宝贝"
		if err := tx.QueryRow("SELECT name FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			if n := strings.TrimSpace(r.String(0)); n != "" {
				senderName = n
			}
			return nil
		}, childID, familyID); err != nil {
			return errors.New("孩子档案不存在")
		}
		lid := GenID("ltr_")
		now := nowMs()
		if _, err := tx.Exec(
			"INSERT INTO family_letters (id, family_id, child_id, sender_role, sender_name, stamp, title, content, bonus_xp, is_read, created_at) VALUES (?, ?, ?, 'child', ?, ?, ?, ?, 0, 0, ?)",
			lid, familyID, childID, senderName, cleanStamp, cleanTitle, cleanContent, now,
		); err != nil {
			return err
		}
		dto = &FamilyLetterDTO{
			ID: lid, FamilyID: familyID, ChildID: childID, ChildName: senderName,
			SenderRole: "child", SenderName: senderName,
			Stamp: cleanStamp, Title: cleanTitle, Content: cleanContent,
			BonusXP: 0, IsRead: false, CreatedAt: now,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return dto, nil
}

func (s *Store) MarkChildLetterReadAndClaim(familyID, childID, letterID string) (int, int, error) {
	claimedXP := 0
	newXP := 0
	err := s.db.WithTx(func(tx *Tx) error {
		var xp int
		if err := tx.QueryRow("SELECT xp FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			xp = r.Int(0)
			return nil
		}, childID, familyID); err != nil {
			return ErrNotFound
		}
		newXP = xp

		var ids []string
		if strings.TrimSpace(letterID) != "" {
			var bonus int
			var alreadyRead int
			if err := tx.QueryRow(
				"SELECT bonus_xp, is_read FROM family_letters WHERE id = ? AND child_id = ? AND family_id = ? AND sender_role = 'parent'",
				func(r SQLiteRow) error {
					bonus = r.Int(0)
					alreadyRead = r.Int(1)
					return nil
				}, letterID, childID, familyID,
			); err == nil && alreadyRead == 0 {
				ids = append(ids, letterID)
				claimedXP += clampInt(bonus, 0, 20)
			}
		} else {
			_ = tx.Query(
				"SELECT id, bonus_xp FROM family_letters WHERE child_id = ? AND family_id = ? AND sender_role = 'parent' AND is_read = 0",
				func(r SQLiteRow) error {
					ids = append(ids, r.String(0))
					claimedXP += clampInt(r.Int(1), 0, 20)
					return nil
				}, childID, familyID,
			)
		}
		for _, lid := range ids {
			if _, err := tx.Exec("UPDATE family_letters SET is_read = 1 WHERE id = ?", lid); err != nil {
				return err
			}
		}
		if claimedXP > 0 {
			updatedXP, _, _, _, _, err := s.applyEarnedPointsLocked(tx, childID, claimedXP)
			if err != nil {
				return err
			}
			newXP = updatedXP
		}
		return nil
	})
	return claimedXP, newXP, err
}

// DailyAdventureXPLimit 每日冒险小剧场战斗最多可获得的成长值上限。
const DailyAdventureXPLimit = 10

// RecordAdventureWin 结算孩子冒险战斗胜利奖励（赢一场 +1 成长值，每日上限 10 点），并累计按难度统计的今日通关次数。
func (s *Store) RecordAdventureWin(familyID, childID, todayStr, difficulty string) (map[string]any, error) {
	if todayStr == "" {
		todayStr = time.Now().In(time.FixedZone("CST", 8*3600)).Format("2006-01-02")
	}
	normDiff := NormalizeDifficulty(difficulty)
	var out map[string]any
	err := s.db.WithTx(func(tx *Tx) error {
		s.syncChildHealthLocked(tx, childID, todayStr)
		var xp int
		var winDate, winCountsRaw string
		var winXP int
		if err := tx.QueryRow(
			"SELECT xp, adventure_win_date, adventure_win_xp, COALESCE(adventure_win_counts, '{}') FROM children WHERE id = ? AND family_id = ?",
			func(r SQLiteRow) error {
				xp = r.Int(0)
				winDate = r.String(1)
				winXP = r.Int(2)
				winCountsRaw = r.String(3)
				return nil
			}, childID, familyID,
		); err != nil {
			return ErrNotFound
		}
		health := "normal"
		healProg := 0
		_ = tx.QueryRow(
			"SELECT pet_health, heal_progress FROM child_pets WHERE child_id = ? ORDER BY is_active DESC, created_at ASC LIMIT 1",
			func(r SQLiteRow) error {
				if h := r.String(0); h != "" {
					health = h
				}
				healProg = r.Int(1)
				return nil
			}, childID,
		)

		var winCounts map[string]int
		if winDate != todayStr {
			winDate = todayStr
			winXP = 0
			winCounts = map[string]int{"easy": 0, "normal": 0, "hard": 0}
		} else {
			winCounts = parseAdventureWinCounts(winCountsRaw)
		}
		winCounts[normDiff]++
		countsJSONBytes, _ := json.Marshal(winCounts)
		countsJSON := string(countsJSONBytes)

		earned := 0
		healUsed := 0
		grownXP := 0
		newXP := xp
		if winXP < DailyAdventureXPLimit {
			earned = 1
			winXP += 1
			if _, err := tx.Exec(
				"UPDATE children SET adventure_win_date = ?, adventure_win_xp = ?, adventure_win_counts = ? WHERE id = ? AND family_id = ?",
				winDate, winXP, countsJSON, childID, familyID,
			); err != nil {
				return err
			}
			updatedXP, hUsed, gXP, hNew, hpNew, err := s.applyEarnedPointsLocked(tx, childID, earned)
			if err != nil {
				return err
			}
			newXP = updatedXP
			healUsed = hUsed
			grownXP = gXP
			health = hNew
			healProg = hpNew
		} else if _, err := tx.Exec(
			"UPDATE children SET adventure_win_date = ?, adventure_win_xp = ?, adventure_win_counts = ? WHERE id = ? AND family_id = ?",
			winDate, winXP, countsJSON, childID, familyID,
		); err != nil {
			return err
		}

		remaining := DailyAdventureXPLimit - winXP
		if remaining < 0 {
			remaining = 0
		}
		out = map[string]any{
			"ok":                 true,
			"earned_xp":          earned,
			"heal_used":          healUsed,
			"grown_xp":           grownXP,
			"new_xp":             newXP,
			"pet_health":         health,
			"heal_progress":      healProg,
			"heal_target":        healTargetForHealth(health),
			"today_adventure_xp": winXP,
			"today_wins_by_diff": winCounts,
			"difficulty":         normDiff,
			"daily_limit":        DailyAdventureXPLimit,
			"remaining":          remaining,
			"reached_limit":      winXP >= DailyAdventureXPLimit,
		}
		return nil
	})
	return out, err
}

func nonEmpty(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

func asStr(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func asInt(v any, def int) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	default:
		return def
	}
}

func asInt64(v any, def int64) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	default:
		return def
	}
}

/* ==================== 系统多厂家 AI（Gemini / 国内 OpenAI 兼容）配置 ==================== */

const (
	DefaultAIProvider    = "gemini"
	DefaultGeminiModel   = "gemini-4-hydrogen"
	DefaultGeminiBaseURL = "https://generativelanguage.googleapis.com"
)

type AIModelOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// GeminiModelOption 保留兼容类型别名。
type GeminiModelOption = AIModelOption

type AIProviderSpec struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Protocol       string          `json:"protocol"` // "openai" | "gemini"
	DefaultBaseURL string          `json:"default_base_url"`
	SupportsVision bool            `json:"supports_vision"`
	Badge          string          `json:"badge"`
	Hint           string          `json:"hint"`
	EnvKeyNames    []string        `json:"-"`
	Models         []AIModelOption `json:"models"`
}

// SupportedGeminiModels 提供可选的当前代次 Gemini 模型列表。
var SupportedGeminiModels = []AIModelOption{
	{ID: "gemini-4-hydrogen", Label: "Gemini 4 Hydrogen（快速轻量 · 推荐默认）"},
	{ID: "gemini-3.5-flash-lite", Label: "Gemini 3.5 Flash-Lite（高并发低延迟）"},
	{ID: "gemini-4-argon", Label: "Gemini 4 Argon（均衡推理）"},
	{ID: "gemini-4-carbon", Label: "Gemini 4 Carbon（深度复杂推理）"},
}

var AIProviders = []AIProviderSpec{
	{
		ID:             "qwen",
		Name:           "通义千问（阿里云百炼）",
		Protocol:       "openai",
		DefaultBaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1",
		SupportsVision: true,
		Badge:          "国内直连 · 推荐全能看图",
		Hint:           "阿里云百炼控制台（bailian.console.aliyun.com）获取 sk- 密钥，国内直连无需代理；支持文本及拍照打卡点评。",
		EnvKeyNames:    []string{"DASHSCOPE_API_KEY"},
		Models: []AIModelOption{
			{ID: "qwen3.8-flash", Label: "qwen3.8-flash（推荐默认 · 极速响应 · 支持图文看图）"},
			{ID: "qwen3.8-max", Label: "qwen3.8-max（高阶推理与高质量文案）"},
			{ID: "qwen4-max", Label: "qwen4-max（旗舰强推理）"},
		},
	},
	{
		ID:             "deepseek",
		Name:           "DeepSeek（深度求索）",
		Protocol:       "openai",
		DefaultBaseURL: "https://api.deepseek.com/v1",
		SupportsVision: false,
		Badge:          "国内直连 · 文本性价比高",
		Hint:           "platform.deepseek.com 申请密钥；总结/写信/出题/萌宠对话极强且极便宜（注：当前对话模型仅支持文本，不支持拍照看图）。",
		EnvKeyNames:    []string{"DEEPSEEK_API_KEY"},
		Models: []AIModelOption{
			{ID: "deepseek-chat", Label: "DeepSeek Chat V3（推荐日常对话/总结/出题）"},
			{ID: "deepseek-reasoner", Label: "DeepSeek Reasoner R1（深度推理）"},
		},
	},
	{
		ID:             "doubao",
		Name:           "豆包（火山方舟 Ark）",
		Protocol:       "openai",
		DefaultBaseURL: "https://ark.cn-beijing.volces.com/api/v3",
		SupportsVision: true,
		Badge:          "国内直连 · 支持看图",
		Hint:           "火山引擎控制台开通模型后，可在上方「自定义模型 ID」填写你的 Model ID 或 ep-xxx 推理接入点。",
		EnvKeyNames:    []string{"ARK_API_KEY"},
		Models: []AIModelOption{
			{ID: "doubao-1-5-pro-32k-250115", Label: "Doubao 1.5 Pro（通用推荐）"},
			{ID: "doubao-1-5-vision-pro-32k-250115", Label: "Doubao 1.5 Vision Pro（拍照看图）"},
		},
	},
	{
		ID:             "zhipu",
		Name:           "智谱清言（BigModel）",
		Protocol:       "openai",
		DefaultBaseURL: "https://open.bigmodel.cn/api/paas/v4",
		SupportsVision: true,
		Badge:          "国内直连 · 支持看图",
		Hint:           "open.bigmodel.cn 注册即有免费/低价额度；glm-4v-flash 支持打卡拍照点评。",
		EnvKeyNames:    []string{"ZHIPU_API_KEY"},
		Models: []AIModelOption{
			{ID: "glm-4.5-air", Label: "GLM-4.5-Air（高速轻量推荐）"},
			{ID: "glm-4v-flash", Label: "GLM-4V-Flash（低成本拍照看图）"},
			{ID: "glm-4-flash", Label: "GLM-4-Flash（高性价比文本）"},
		},
	},
	{
		ID:             "kimi",
		Name:           "Kimi（月之暗面 Moonshot）",
		Protocol:       "openai",
		DefaultBaseURL: "https://api.moonshot.cn/v1",
		SupportsVision: true,
		Badge:          "国内直连 · 支持看图",
		Hint:           "platform.moonshot.cn 获取 sk- 密钥，文风细腻适合写亲子表扬信与鼓励回复。",
		EnvKeyNames:    []string{"MOONSHOT_API_KEY"},
		Models: []AIModelOption{
			{ID: "moonshot-v1-auto", Label: "Moonshot v1 Auto（通用对话推荐）"},
			{ID: "moonshot-v1-8k-vision-preview", Label: "Moonshot v1 Vision（支持看图）"},
		},
	},
	{
		ID:             "openai",
		Name:           "通用 OpenAI 兼容（OpenAI / OneAPI / 硅基流动）",
		Protocol:       "openai",
		DefaultBaseURL: "https://api.openai.com/v1",
		SupportsVision: true,
		Badge:          "通用协议 · 自定义中转",
		Hint:           "兼容所有 /v1/chat/completions 接口（如 SiliconFlow、OneAPI、NewAPI、OpenAI 官方），请自行填写对应 Base URL 与模型 ID。",
		EnvKeyNames:    []string{"OPENAI_API_KEY"},
		Models: []AIModelOption{
			{ID: "gpt-4.1-mini", Label: "GPT-4.1 Mini（均衡多模态）"},
			{ID: "gpt-4o-mini", Label: "GPT-4o Mini（轻量快响）"},
			{ID: "Qwen/Qwen2.5-7B-Instruct", Label: "Qwen2.5-7B（硅基流动等常用）"},
		},
	},
	{
		ID:             "gemini",
		Name:           "Google Gemini（官方 / 反代）",
		Protocol:       "gemini",
		DefaultBaseURL: DefaultGeminiBaseURL,
		SupportsVision: true,
		Badge:          "海外 / 需结算或反代",
		Hint:           "通过 Interactions API v1 调用；直连需海外节点或配置反代 Base URL，并确认项目已启用计费或免费层资格。",
		EnvKeyNames:    []string{"GEMINI_API_KEY"},
		Models:         SupportedGeminiModels,
	},
}

func findAIProviderSpec(id string) (AIProviderSpec, bool) {
	norm := strings.ToLower(strings.TrimSpace(id))
	for _, sp := range AIProviders {
		if sp.ID == norm {
			return sp, true
		}
	}
	return AIProviderSpec{}, false
}

func defaultProviderSpec() AIProviderSpec {
	sp, _ := findAIProviderSpec(DefaultAIProvider)
	return sp
}

type AIProviderView struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Protocol       string          `json:"protocol"`
	DefaultBaseURL string          `json:"default_base_url"`
	SupportsVision bool            `json:"supports_vision"`
	Badge          string          `json:"badge"`
	Hint           string          `json:"hint"`
	HasKey         bool            `json:"has_key"`
	MaskedKey      string          `json:"masked_key"`
	KeySource      string          `json:"key_source"`
	Model          string          `json:"model"`
	BaseURL        string          `json:"base_url"`
	Models         []AIModelOption `json:"models"`
}

type AISettings struct {
	Provider       string
	ProviderName   string
	Protocol       string // "openai" | "gemini"
	SupportsVision bool
	Enabled        bool
	APIKey         string
	KeySource      string // "db" | "env" | "none"
	Model          string
	BaseURL        string
	SystemPrompt   string
	UpdatedAt      int64
}

type AISettingsDTO struct {
	Provider        string           `json:"provider"`
	ProviderName    string           `json:"provider_name"`
	Protocol        string           `json:"protocol"`
	SupportsVision  bool             `json:"supports_vision"`
	Enabled         bool             `json:"enabled"`
	HasKey          bool             `json:"has_key"`
	MaskedKey       string           `json:"masked_key"`
	KeySource       string           `json:"key_source"`
	Model           string           `json:"model"`
	BaseURL         string           `json:"base_url"`
	SystemPrompt    string           `json:"system_prompt"`
	UpdatedAt       int64            `json:"updated_at"`
	Ready           bool             `json:"ready"`
	SupportedModels []AIModelOption  `json:"supported_models"`
	Providers       []AIProviderView `json:"providers"`
}

type AISettingsInput struct {
	Provider     *string `json:"provider"`
	Enabled      *bool   `json:"enabled"`
	APIKey       *string `json:"api_key"`
	ClearKey     bool    `json:"clear_key"`
	Model        *string `json:"model"`
	BaseURL      *string `json:"base_url"`
	SystemPrompt *string `json:"system_prompt"`
}

func maskAPIKey(raw string) string {
	k := strings.TrimSpace(raw)
	if k == "" {
		return ""
	}
	r := []rune(k)
	if len(r) <= 8 {
		return strings.Repeat("*", len(r))
	}
	return string(r[:4]) + "••••" + string(r[len(r)-4:])
}

func sanitizeAIBaseURL(raw, fallback string) (string, error) {
	u := strings.TrimSpace(raw)
	if u == "" {
		return fallback, nil
	}
	u = strings.TrimRight(u, "/")
	if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
		return "", errors.New("API 地址必须以 https:// 或 http:// 开头")
	}
	return u, nil
}

func sanitizeGeminiBaseURL(raw string) (string, error) {
	return sanitizeAIBaseURL(raw, DefaultGeminiBaseURL)
}

func resolveProviderFields(vals map[string]string, spec AIProviderSpec, isActive bool) (apiKey, keySource, model, baseURL string) {
	var dbKey, dbModel, dbBase string
	if spec.ID == "gemini" {
		dbKey = strings.TrimSpace(vals["gemini_api_key"])
		if dbKey == "" {
			dbKey = strings.TrimSpace(vals["ai_gemini_api_key"])
		}
		dbModel = strings.TrimSpace(vals["gemini_model"])
		dbBase = strings.TrimSpace(vals["gemini_base_url"])
	} else {
		dbKey = strings.TrimSpace(vals["ai_"+spec.ID+"_api_key"])
		dbModel = strings.TrimSpace(vals["ai_"+spec.ID+"_model"])
		dbBase = strings.TrimSpace(vals["ai_"+spec.ID+"_base_url"])
	}

	envKey := ""
	for _, envName := range spec.EnvKeyNames {
		if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
			envKey = v
			break
		}
	}
	if envKey == "" && isActive {
		envKey = strings.TrimSpace(os.Getenv("AI_API_KEY"))
	}

	keySource = "none"
	if dbKey != "" {
		apiKey = dbKey
		keySource = "db"
	} else if envKey != "" {
		apiKey = envKey
		keySource = "env"
	}

	model = dbModel
	if model == "" && spec.ID == "gemini" {
		model = strings.TrimSpace(os.Getenv("GEMINI_MODEL"))
	}
	if model == "" && len(spec.Models) > 0 {
		model = spec.Models[0].ID
	}

	baseURL = dbBase
	if baseURL == "" && spec.ID == "gemini" {
		baseURL = strings.TrimSpace(os.Getenv("GEMINI_BASE_URL"))
	}
	if cleanURL, err := sanitizeAIBaseURL(baseURL, spec.DefaultBaseURL); err == nil {
		baseURL = cleanURL
	} else {
		baseURL = spec.DefaultBaseURL
	}
	return apiKey, keySource, model, baseURL
}

func (s *Store) loadRawAISettingMap() (map[string]string, int64, error) {
	vals := make(map[string]string)
	var latestUpdated int64
	err := s.db.WithLock(func(tx *Tx) error {
		return tx.Query(
			"SELECT key, value, updated_at FROM system_settings WHERE key LIKE 'gemini_%' OR key LIKE 'ai_%'",
			func(r SQLiteRow) error {
				vals[r.String(0)] = r.String(1)
				if u := r.Int64(2); u > latestUpdated {
					latestUpdated = u
				}
				return nil
			},
		)
	})
	return vals, latestUpdated, err
}

func (s *Store) GetAISettings() (AISettings, error) {
	vals, latestUpdated, err := s.loadRawAISettingMap()
	if err != nil {
		return AISettings{}, err
	}

	provID := strings.ToLower(strings.TrimSpace(vals["ai_provider"]))
	if provID == "" {
		provID = strings.ToLower(strings.TrimSpace(os.Getenv("AI_PROVIDER")))
	}
	spec, ok := findAIProviderSpec(provID)
	if !ok {
		spec = defaultProviderSpec()
	}

	apiKey, keySource, model, baseURL := resolveProviderFields(vals, spec, true)

	enabled := apiKey != ""
	if rawEn, ok := vals["ai_enabled"]; ok && strings.TrimSpace(rawEn) != "" {
		enabled = rawEn == "1" || strings.EqualFold(strings.TrimSpace(rawEn), "true")
	} else if rawEn, ok := vals["gemini_enabled"]; ok && strings.TrimSpace(rawEn) != "" {
		enabled = rawEn == "1" || strings.EqualFold(strings.TrimSpace(rawEn), "true")
	}

	sysPrompt := strings.TrimSpace(vals["ai_system_prompt"])
	if sysPrompt == "" {
		sysPrompt = strings.TrimSpace(vals["gemini_system_prompt"])
	}

	return AISettings{
		Provider:       spec.ID,
		ProviderName:   spec.Name,
		Protocol:       spec.Protocol,
		SupportsVision: spec.SupportsVision,
		Enabled:        enabled,
		APIKey:         apiKey,
		KeySource:      keySource,
		Model:          model,
		BaseURL:        baseURL,
		SystemPrompt:   sysPrompt,
		UpdatedAt:      latestUpdated,
	}, nil
}

func (s *Store) SetSystemSetting(key, value string) error {
	return s.db.WithTx(func(tx *Tx) error {
		_, err := tx.Exec(
			`INSERT INTO system_settings (key, value, updated_at) VALUES (?, ?, ?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			key, value, nowMs(),
		)
		return err
	})
}

func (s *Store) GetSystemSetting(key string) string {
	var val string
	_ = s.db.WithLock(func(tx *Tx) error {
		_ = tx.QueryRow("SELECT value FROM system_settings WHERE key = ?", func(r SQLiteRow) error {
			val = r.String(0)
			return nil
		}, key)
		return nil
	})
	return val
}

func (s *Store) GetAISettingsView() (AISettingsDTO, error) {
	vals, latestUpdated, err := s.loadRawAISettingMap()
	if err != nil {
		return AISettingsDTO{}, err
	}
	cfg, err := s.GetAISettings()
	if err != nil {
		return AISettingsDTO{}, err
	}

	provViews := make([]AIProviderView, 0, len(AIProviders))
	var activeModels []AIModelOption
	for _, sp := range AIProviders {
		k, src, m, b := resolveProviderFields(vals, sp, sp.ID == cfg.Provider)
		if sp.ID == cfg.Provider {
			activeModels = sp.Models
		}
		provViews = append(provViews, AIProviderView{
			ID:             sp.ID,
			Name:           sp.Name,
			Protocol:       sp.Protocol,
			DefaultBaseURL: sp.DefaultBaseURL,
			SupportsVision: sp.SupportsVision,
			Badge:          sp.Badge,
			Hint:           sp.Hint,
			HasKey:         k != "",
			MaskedKey:      maskAPIKey(k),
			KeySource:      src,
			Model:          m,
			BaseURL:        b,
			Models:         sp.Models,
		})
	}
	if activeModels == nil {
		activeModels = SupportedGeminiModels
	}

	return AISettingsDTO{
		Provider:        cfg.Provider,
		ProviderName:    cfg.ProviderName,
		Protocol:        cfg.Protocol,
		SupportsVision:  cfg.SupportsVision,
		Enabled:         cfg.Enabled,
		HasKey:          cfg.APIKey != "",
		MaskedKey:       maskAPIKey(cfg.APIKey),
		KeySource:       cfg.KeySource,
		Model:           cfg.Model,
		BaseURL:         cfg.BaseURL,
		SystemPrompt:    cfg.SystemPrompt,
		UpdatedAt:       latestUpdated,
		Ready:           cfg.Enabled && cfg.APIKey != "",
		SupportedModels: activeModels,
		Providers:       provViews,
	}, nil
}

func (s *Store) SaveAISettings(in AISettingsInput) (AISettingsDTO, error) {
	now := nowMs()
	upsert := func(tx *Tx, k, v string) error {
		_, err := tx.Exec(
			`INSERT INTO system_settings (key, value, updated_at) VALUES (?, ?, ?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			k, v, now,
		)
		return err
	}

	curCfg, _ := s.GetAISettings()
	targetSpec, ok := findAIProviderSpec(curCfg.Provider)
	if !ok {
		targetSpec = defaultProviderSpec()
	}
	if in.Provider != nil && strings.TrimSpace(*in.Provider) != "" {
		chosen, valid := findAIProviderSpec(*in.Provider)
		if !valid {
			return AISettingsDTO{}, errors.New("不支持的模型厂家：" + strings.TrimSpace(*in.Provider))
		}
		targetSpec = chosen
	}

	keySettingName := "ai_" + targetSpec.ID + "_api_key"
	modelSettingName := "ai_" + targetSpec.ID + "_model"
	baseSettingName := "ai_" + targetSpec.ID + "_base_url"
	if targetSpec.ID == "gemini" {
		keySettingName = "gemini_api_key"
		modelSettingName = "gemini_model"
		baseSettingName = "gemini_base_url"
	}

	err := s.db.WithTx(func(tx *Tx) error {
		if err := upsert(tx, "ai_provider", targetSpec.ID); err != nil {
			return err
		}
		if in.ClearKey {
			if err := upsert(tx, keySettingName, ""); err != nil {
				return err
			}
			if targetSpec.ID == "gemini" {
				if err := upsert(tx, "ai_gemini_api_key", ""); err != nil {
					return err
				}
			}
		} else if in.APIKey != nil {
			trimmed := strings.TrimSpace(*in.APIKey)
			if trimmed != "" {
				if len(trimmed) < 8 {
					return errors.New("API Key 格式太短，请检查后重填")
				}
				if err := upsert(tx, keySettingName, trimmed); err != nil {
					return err
				}
			}
		}
		if in.Enabled != nil {
			val := "false"
			if *in.Enabled {
				val = "true"
			}
			if err := upsert(tx, "ai_enabled", val); err != nil {
				return err
			}
			if err := upsert(tx, "gemini_enabled", val); err != nil {
				return err
			}
		}
		if in.Model != nil {
			m := strings.TrimSpace(*in.Model)
			if m == "" && len(targetSpec.Models) > 0 {
				m = targetSpec.Models[0].ID
			}
			if err := upsert(tx, modelSettingName, truncateRunes(m, 120)); err != nil {
				return err
			}
		}
		if in.BaseURL != nil {
			cleanURL, err := sanitizeAIBaseURL(*in.BaseURL, targetSpec.DefaultBaseURL)
			if err != nil {
				return err
			}
			if err := upsert(tx, baseSettingName, cleanURL); err != nil {
				return err
			}
		}
		if in.SystemPrompt != nil {
			sp := truncateRunes(strings.TrimSpace(*in.SystemPrompt), 600)
			if err := upsert(tx, "ai_system_prompt", sp); err != nil {
				return err
			}
			if err := upsert(tx, "gemini_system_prompt", sp); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return AISettingsDTO{}, err
	}
	return s.GetAISettingsView()
}

func (s *Store) IsGeminiReady() bool {
	cfg, err := s.GetAISettings()
	if err != nil {
		return false
	}
	return cfg.Enabled && strings.TrimSpace(cfg.APIKey) != ""
}

type CheckinLogDetailForAI struct {
	ID          string
	FamilyID    string
	ChildID     string
	ChildName   string
	ChildAge    int
	TaskLabel   string
	Pts         int
	CheckinDate string
	PhotoData   string
}

func (s *Store) GetCheckinLogDetailForFamily(familyID, logID string) (*CheckinLogDetailForAI, error) {
	var out *CheckinLogDetailForAI
	err := s.db.WithLock(func(tx *Tx) error {
		return tx.QueryRow(`
			SELECT cl.id, cl.family_id, cl.child_id, COALESCE(c.name, '宝贝'), COALESCE(c.age, 7),
			       cl.task_label, cl.pts, cl.checkin_date, cl.photo_data
			FROM checkin_logs cl
			LEFT JOIN children c ON c.id = cl.child_id
			WHERE cl.id = ? AND cl.family_id = ?`,
			func(r SQLiteRow) error {
				out = &CheckinLogDetailForAI{
					ID:          r.String(0),
					FamilyID:    r.String(1),
					ChildID:     r.String(2),
					ChildName:   r.String(3),
					ChildAge:    NormalizeAge(r.Int(4)),
					TaskLabel:   r.String(5),
					Pts:         r.Int(6),
					CheckinDate: r.String(7),
					PhotoData:   r.String(8),
				}
				return nil
			}, logID, familyID,
		)
	})
	if err != nil || out == nil {
		return nil, ErrNotFound
	}
	return out, nil
}

func (s *Store) SaveCheckinAIReview(logID string, review *AIPhotoReviewResult) error {
	if strings.TrimSpace(logID) == "" || review == nil {
		return nil
	}
	raw, err := json.Marshal(review)
	if err != nil {
		return err
	}
	return s.db.WithTx(func(tx *Tx) error {
		_, err := tx.Exec("UPDATE checkin_logs SET ai_review = ? WHERE id = ?", string(raw), logID)
		return err
	})
}

func (s *Store) GetFamilyMemberNamesForAI(familyID, parentID, childID string) (parentName string, childName string, childAge int) {
	parentName = "爸爸妈妈"
	childName = "宝贝"
	childAge = 7
	_ = s.db.WithLock(func(tx *Tx) error {
		if strings.TrimSpace(parentID) != "" {
			_ = tx.QueryRow("SELECT display_name FROM parents WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
				if v := strings.TrimSpace(r.String(0)); v != "" {
					parentName = v
				}
				return nil
			}, parentID, familyID)
		}
		if strings.TrimSpace(childID) != "" && childID != "all" {
			_ = tx.QueryRow("SELECT name, age FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
				if v := strings.TrimSpace(r.String(0)); v != "" {
					childName = v
				}
				childAge = NormalizeAge(r.Int(1))
				return nil
			}, childID, familyID)
		} else {
			_ = tx.QueryRow("SELECT name, age FROM children WHERE family_id = ? ORDER BY created_at ASC LIMIT 1", func(r SQLiteRow) error {
				if childID == "all" {
					childName = "孩子们"
				} else if v := strings.TrimSpace(r.String(0)); v != "" {
					childName = v
				}
				childAge = NormalizeAge(r.Int(1))
				return nil
			}, familyID)
		}
		return nil
	})
	return parentName, childName, childAge
}

type CustomQuizDTO struct {
	ID         string   `json:"id"`
	AgeGroup   string   `json:"age_group"`
	Difficulty string   `json:"difficulty"`
	Category   string   `json:"category"`
	Topic      string   `json:"topic"`
	Question   string   `json:"question"`
	Options    []string `json:"options"`
	AnswerIdx  int      `json:"answer_idx"`
	Explain    string   `json:"explain,omitempty"`
	CreatedAt  int64    `json:"created_at"`
}

func (s *Store) SaveCustomQuizQuestions(familyID, topic string, age int, diff string, qs []QuizQuestion) ([]CustomQuizDTO, error) {
	if strings.TrimSpace(familyID) == "" {
		return nil, errors.New("缺少家庭标识")
	}
	if len(qs) == 0 {
		return nil, errors.New("请先生成或传入要推送的题目")
	}
	ageGroup, _ := AgeGroupForAge(NormalizeAge(age))
	normDiff := NormalizeDifficulty(diff)
	cleanTopic := truncateRunes(strings.TrimSpace(topic), 40)
	now := nowMs()
	saved := make([]CustomQuizDTO, 0, len(qs))

	err := s.db.WithTx(func(tx *Tx) error {
		existing := make(map[string]bool)
		_ = tx.Query("SELECT question FROM custom_quiz_questions WHERE family_id = ?", func(r SQLiteRow) error {
			existing[strings.TrimSpace(r.String(0))] = true
			return nil
		}, familyID)

		for i, q := range qs {
			qt := strings.TrimSpace(q.Question)
			if qt == "" || len(q.Options) < 2 || existing[qt] {
				continue
			}
			opts := make([]string, 0, len(q.Options))
			for _, o := range q.Options {
				trimmed := strings.TrimSpace(o)
				if trimmed != "" {
					opts = append(opts, trimmed)
				}
			}
			if len(opts) < 2 {
				continue
			}
			ansIdx := q.AnswerIdx
			if ansIdx < 0 || ansIdx >= len(opts) {
				ansIdx = 0
			}
			optsJSON, err := json.Marshal(opts)
			if err != nil {
				continue
			}
			cat := nonEmpty(strings.TrimSpace(q.Category), "家长定制")
			id := GenID("cq_")
			ts := now + int64(i)
			if _, err := tx.Exec(
				`INSERT INTO custom_quiz_questions (id, family_id, age_group, difficulty, category, topic, question, options_json, answer_idx, explain, created_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				id, familyID, ageGroup, normDiff, cat, cleanTopic, qt, string(optsJSON), ansIdx, strings.TrimSpace(q.Explain), ts,
			); err != nil {
				return err
			}
			existing[qt] = true
			saved = append(saved, CustomQuizDTO{
				ID:         id,
				AgeGroup:   ageGroup,
				Difficulty: normDiff,
				Category:   cat,
				Topic:      cleanTopic,
				Question:   qt,
				Options:    opts,
				AnswerIdx:  ansIdx,
				Explain:    strings.TrimSpace(q.Explain),
				CreatedAt:  ts,
			})
		}

		// 每个家庭最多保留最新 40 道定制闯关题
		_, _ = tx.Exec(
			`DELETE FROM custom_quiz_questions WHERE family_id = ? AND id NOT IN (
				SELECT id FROM custom_quiz_questions WHERE family_id = ? ORDER BY created_at DESC LIMIT 40
			)`,
			familyID, familyID,
		)
		return nil
	})
	return saved, err
}

func (s *Store) ListCustomQuizQuestions(familyID string) ([]CustomQuizDTO, error) {
	out := make([]CustomQuizDTO, 0)
	err := s.db.WithLock(func(tx *Tx) error {
		return tx.Query(
			`SELECT id, age_group, difficulty, category, topic, question, options_json, answer_idx, explain, created_at
			 FROM custom_quiz_questions WHERE family_id = ? ORDER BY created_at DESC`,
			func(r SQLiteRow) error {
				var opts []string
				_ = json.Unmarshal([]byte(r.String(6)), &opts)
				out = append(out, CustomQuizDTO{
					ID:         r.String(0),
					AgeGroup:   r.String(1),
					Difficulty: r.String(2),
					Category:   r.String(3),
					Topic:      r.String(4),
					Question:   r.String(5),
					Options:    opts,
					AnswerIdx:  r.Int(7),
					Explain:    r.String(8),
					CreatedAt:  r.Int64(9),
				})
				return nil
			},
			familyID,
		)
	})
	return out, err
}

func (s *Store) DeleteCustomQuizQuestion(familyID, id string) error {
	cleanID := strings.TrimSpace(id)
	return s.db.WithTx(func(tx *Tx) error {
		if cleanID == "" || cleanID == "all" {
			_, err := tx.Exec("DELETE FROM custom_quiz_questions WHERE family_id = ?", familyID)
			return err
		}
		_, err := tx.Exec("DELETE FROM custom_quiz_questions WHERE id = ? AND family_id = ?", cleanID, familyID)
		return err
	})
}

func (s *Store) QueryCustomQuizForChild(familyID, diff string, excludeIDs map[string]bool, limit int) []QuizQuestion {
	if limit <= 0 || strings.TrimSpace(familyID) == "" {
		return nil
	}
	normDiff := NormalizeDifficulty(diff)
	all, err := s.ListCustomQuizQuestions(familyID)
	if err != nil || len(all) == 0 {
		return nil
	}
	var exact, rest []QuizQuestion
	for _, item := range all {
		if excludeIDs != nil && excludeIDs[item.ID] {
			continue
		}
		if len(item.Options) < 2 {
			continue
		}
		q := QuizQuestion{
			ID:         item.ID,
			Category:   nonEmpty(item.Category, "家长定制"),
			AgeGroup:   item.AgeGroup,
			Difficulty: nonEmpty(item.Difficulty, normDiff),
			Question:   item.Question,
			Options:    item.Options,
			AnswerIdx:  item.AnswerIdx,
			Explain:    item.Explain,
			IsOnline:   true,
			IsCustom:   true,
		}
		if q.Difficulty == normDiff {
			exact = append(exact, q)
		} else {
			rest = append(rest, q)
		}
	}
	out := make([]QuizQuestion, 0, limit)
	for _, q := range append(exact, rest...) {
		out = append(out, q)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func (s *Store) UpdatePolaroidAICaption(familyID, childID, polaroidID, caption string) error {
	clean := truncateRunes(strings.TrimSpace(caption), 100)
	if clean == "" || strings.TrimSpace(polaroidID) == "" {
		return nil
	}
	return s.db.WithTx(func(tx *Tx) error {
		_, err := tx.Exec(
			"UPDATE polaroids SET ai_caption = ? WHERE id = ? AND family_id = ? AND child_id = ?",
			clean, polaroidID, familyID, childID,
		)
		return err
	})
}

const DefaultMaxOwnedGroups = 3

func NormalizeTaskMaxPhotos(requirePhoto bool, n int) int {
	if !requirePhoto {
		return 1
	}
	if n < 1 {
		return 1
	}
	if n > 20 {
		return 20
	}
	return n
}

func taskMaxCheckins(t TaskDTO) int {
	return NormalizeTaskMaxPhotos(t.RequirePhoto, t.MaxPhotos)
}

func computeTodayDoneIDs(tasks []TaskDTO, counts map[string]int) []string {
	done := make([]string, 0)
	seen := make(map[string]bool)
	for _, t := range tasks {
		if counts[t.ID] >= taskMaxCheckins(t) && !seen[t.ID] {
			seen[t.ID] = true
			done = append(done, t.ID)
		}
	}
	return done
}

func (s *Store) migrateCheckinLogsMultiCheckin() error {
	var tblSQL string
	_ = s.db.WithLock(func(tx *Tx) error {
		_ = tx.QueryRow("SELECT COALESCE(sql, '') FROM sqlite_master WHERE type = 'table' AND name = 'checkin_logs'", func(r SQLiteRow) error {
			tblSQL = r.String(0)
			return nil
		})
		return nil
	})
	if !strings.Contains(strings.ToUpper(tblSQL), "UNIQUE") {
		return s.db.ExecRaw("CREATE INDEX IF NOT EXISTS idx_checkin_child_task_date ON checkin_logs(child_id, task_id, checkin_date)")
	}
	return s.db.WithTx(func(tx *Tx) error {
		if _, err := tx.Exec(`
			CREATE TABLE checkin_logs_new (
				id TEXT PRIMARY KEY,
				family_id TEXT NOT NULL REFERENCES families(id) ON DELETE CASCADE,
				child_id TEXT NOT NULL REFERENCES children(id) ON DELETE CASCADE,
				task_id TEXT NOT NULL,
				task_label TEXT NOT NULL,
				pts INTEGER NOT NULL,
				actual_count INTEGER,
				actual_duration INTEGER,
				photo_data TEXT NOT NULL DEFAULT '',
				ai_review TEXT NOT NULL DEFAULT '',
				log_type TEXT NOT NULL DEFAULT 'checkin',
				checkin_date TEXT NOT NULL,
				created_at INTEGER NOT NULL
			)
		`); err != nil {
			return err
		}
		if _, err := tx.Exec(`
			INSERT INTO checkin_logs_new (id, family_id, child_id, task_id, task_label, pts, actual_count, actual_duration, photo_data, ai_review, log_type, checkin_date, created_at)
			SELECT id, family_id, child_id, task_id, task_label, pts, actual_count, actual_duration, COALESCE(photo_data, ''), COALESCE(ai_review, ''), COALESCE(log_type, 'checkin'), checkin_date, created_at
			FROM checkin_logs
		`); err != nil {
			return err
		}
		if _, err := tx.Exec("DROP TABLE checkin_logs"); err != nil {
			return err
		}
		if _, err := tx.Exec("ALTER TABLE checkin_logs_new RENAME TO checkin_logs"); err != nil {
			return err
		}
		if _, err := tx.Exec("CREATE INDEX IF NOT EXISTS idx_checkin_child_task_date ON checkin_logs(child_id, task_id, checkin_date)"); err != nil {
			return err
		}
		return nil
	})
}

func NormalizeMaxOwnedGroups(n int) int {
	if n < 0 {
		return 0
	}
	if n > 20 {
		return 20
	}
	return n
}

var DefaultDiscoverModules = []string{"focus", "adventure", "dex", "rope_jump", "timetable", "challenges", "health", "dino_word"}

func isValidDiscoverModule(id string) bool {
	switch id {
	case "focus", "adventure", "dex", "rope_jump", "timetable", "challenges", "health", "dino_word":
		return true
	default:
		return false
	}
}

func NormalizeDiscoverModules(raw []string) []string {
	out := make([]string, 0, len(DefaultDiscoverModules))
	seen := make(map[string]bool)
	for _, m := range raw {
		clean := strings.TrimSpace(strings.ToLower(m))
		if isValidDiscoverModule(clean) && !seen[clean] {
			seen[clean] = true
			out = append(out, clean)
		}
	}
	return out
}

func parseDiscoverModulesJSON(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" {
		return append([]string(nil), DefaultDiscoverModules...)
	}
	var list []string
	if err := json.Unmarshal([]byte(trimmed), &list); err != nil {
		return append([]string(nil), DefaultDiscoverModules...)
	}
	return NormalizeDiscoverModules(list)
}

func encodeDiscoverModulesJSON(mods []string) string {
	norm := NormalizeDiscoverModules(mods)
	b, err := json.Marshal(norm)
	if err != nil {
		return "[]"
	}
	return string(b)
}

type PetChatTurn struct {
	ID        string `json:"id"`
	Role      string `json:"role"`
	Content   string `json:"content"`
	CreatedAt int64  `json:"created_at"`
}

func (s *Store) ListRecentPetChatTurns(familyID, childID string, limit int) []PetChatTurn {
	if limit <= 0 || limit > 40 {
		limit = 12
	}
	var desc []PetChatTurn
	_ = s.db.WithLock(func(tx *Tx) error {
		return tx.Query(
			`SELECT id, role, content, created_at FROM pet_chat_history
			 WHERE family_id = ? AND child_id = ? ORDER BY created_at DESC LIMIT ?`,
			func(r SQLiteRow) error {
				desc = append(desc, PetChatTurn{
					ID:        r.String(0),
					Role:      r.String(1),
					Content:   r.String(2),
					CreatedAt: r.Int64(3),
				})
				return nil
			},
			familyID, childID, limit,
		)
	})
	for i, j := 0, len(desc)-1; i < j; i, j = i+1, j-1 {
		desc[i], desc[j] = desc[j], desc[i]
	}
	if desc == nil {
		return []PetChatTurn{}
	}
	return desc
}

func (s *Store) AppendPetChatTurn(familyID, childID, userMsg, assistantReply string) error {
	u := truncateRunes(strings.TrimSpace(userMsg), 300)
	a := truncateRunes(strings.TrimSpace(assistantReply), 300)
	if u == "" && a == "" {
		return nil
	}
	now := nowMs()
	return s.db.WithTx(func(tx *Tx) error {
		if u != "" {
			if _, err := tx.Exec(
				`INSERT INTO pet_chat_history (id, family_id, child_id, role, content, created_at) VALUES (?, ?, ?, 'user', ?, ?)`,
				GenID("pch_"), familyID, childID, u, now,
			); err != nil {
				return err
			}
		}
		if a != "" {
			if _, err := tx.Exec(
				`INSERT INTO pet_chat_history (id, family_id, child_id, role, content, created_at) VALUES (?, ?, ?, 'assistant', ?, ?)`,
				GenID("pch_"), familyID, childID, a, now+1,
			); err != nil {
				return err
			}
		}
		_, _ = tx.Exec(
			`DELETE FROM pet_chat_history WHERE child_id = ? AND id NOT IN (
				SELECT id FROM pet_chat_history WHERE child_id = ? ORDER BY created_at DESC LIMIT 30
			)`,
			childID, childID,
		)
		return nil
	})
}

func (s *Store) ClearPetChatHistory(familyID, childID string) error {
	return s.db.WithTx(func(tx *Tx) error {
		if _, err := tx.Exec("DELETE FROM pet_chat_history WHERE family_id = ? AND child_id = ?", familyID, childID); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE children SET pet_chat_count_today = 0 WHERE id = ? AND family_id = ?", childID, familyID)
		return err
	})
}

const (
	DefaultPetChatNudgeAfter = 4
	DefaultPetChatSleepStart = "21:00"
)

func NormalizePetChatNudgeAfter(n int) int {
	if n <= 0 {
		return DefaultPetChatNudgeAfter
	}
	if n < 2 {
		return 2
	}
	if n > 20 {
		return 20
	}
	return n
}

func NormalizePetChatSleepStart(raw string) string {
	clean := strings.TrimSpace(strings.ToLower(raw))
	if clean == "off" || clean == "none" {
		return "off"
	}
	if len(clean) == 5 && clean[2] == ':' &&
		clean[0] >= '0' && clean[0] <= '9' && clean[1] >= '0' && clean[1] <= '9' &&
		clean[3] >= '0' && clean[3] <= '9' && clean[4] >= '0' && clean[4] <= '9' {
		h := int(clean[0]-'0')*10 + int(clean[1]-'0')
		m := int(clean[3]-'0')*10 + int(clean[4]-'0')
		if h >= 18 && h <= 23 && m >= 0 && m <= 59 {
			return fmt.Sprintf("%02d:%02d", h, m)
		}
	}
	return DefaultPetChatSleepStart
}

type PetChatQuotaStatus struct {
	Enabled          bool   `json:"enabled"`
	NudgeAfter       int    `json:"nudge_after"`
	SleepStart       string `json:"sleep_start"`
	ConsecutiveTurns int    `json:"consecutive_turns"`
	Allowed          bool   `json:"allowed"`
}

type PetChatAlertDTO struct {
	ID         string `json:"id"`
	ChildID    string `json:"child_id"`
	ChildName  string `json:"child_name"`
	Severity   string `json:"severity"`
	Reason     string `json:"reason"`
	Suggestion string `json:"suggestion"`
	CreatedAt  int64  `json:"created_at"`
}

func (s *Store) GetPetChatQuotaStatus(familyID, childID, todayStr string) (PetChatQuotaStatus, error) {
	var out PetChatQuotaStatus
	err := s.db.WithLock(func(tx *Tx) error {
		var enabledInt, nudgeVal, countToday int
		var sleepStart, countDate string
		if err := tx.QueryRow(
			"SELECT COALESCE(pet_chat_enabled, 1), COALESCE(pet_chat_nudge_after, 4), COALESCE(pet_chat_sleep_start, '21:00'), COALESCE(pet_chat_count_date, ''), COALESCE(pet_chat_count_today, 0) FROM children WHERE id = ? AND family_id = ?",
			func(r SQLiteRow) error {
				enabledInt = r.Int(0)
				nudgeVal = NormalizePetChatNudgeAfter(r.Int(1))
				sleepStart = NormalizePetChatSleepStart(r.String(2))
				countDate = r.String(3)
				countToday = r.Int(4)
				return nil
			}, childID, familyID,
		); err != nil {
			return ErrNotFound
		}
		streak := 0
		if countDate == todayStr && countToday > 0 {
			streak = countToday
		}
		enabled := enabledInt != 0
		out = PetChatQuotaStatus{
			Enabled:          enabled,
			NudgeAfter:       nudgeVal,
			SleepStart:       sleepStart,
			ConsecutiveTurns: streak,
			Allowed:          enabled,
		}
		return nil
	})
	return out, err
}

func (s *Store) CheckAndConsumePetChatQuota(familyID, childID, todayStr string, consume bool) (PetChatQuotaStatus, error) {
	var out PetChatQuotaStatus
	err := s.db.WithTx(func(tx *Tx) error {
		var enabledInt, nudgeVal, countToday int
		var sleepStart, countDate string
		if err := tx.QueryRow(
			"SELECT COALESCE(pet_chat_enabled, 1), COALESCE(pet_chat_nudge_after, 4), COALESCE(pet_chat_sleep_start, '21:00'), COALESCE(pet_chat_count_date, ''), COALESCE(pet_chat_count_today, 0) FROM children WHERE id = ? AND family_id = ?",
			func(r SQLiteRow) error {
				enabledInt = r.Int(0)
				nudgeVal = NormalizePetChatNudgeAfter(r.Int(1))
				sleepStart = NormalizePetChatSleepStart(r.String(2))
				countDate = r.String(3)
				countToday = r.Int(4)
				return nil
			}, childID, familyID,
		); err != nil {
			return ErrNotFound
		}
		streak := 0
		if countDate == todayStr && countToday > 0 {
			streak = countToday
		}
		enabled := enabledInt != 0
		if !enabled {
			out = PetChatQuotaStatus{
				Enabled:          false,
				NudgeAfter:       nudgeVal,
				SleepStart:       sleepStart,
				ConsecutiveTurns: streak,
				Allowed:          false,
			}
			return nil
		}
		if consume {
			streak++
			if _, err := tx.Exec(
				"UPDATE children SET pet_chat_count_date = ?, pet_chat_count_today = ? WHERE id = ? AND family_id = ?",
				todayStr, streak, childID, familyID,
			); err != nil {
				return err
			}
		}
		out = PetChatQuotaStatus{
			Enabled:          true,
			NudgeAfter:       nudgeVal,
			SleepStart:       sleepStart,
			ConsecutiveTurns: streak,
			Allowed:          true,
		}
		return nil
	})
	return out, err
}

func DetectPetChatSafetySignal(msg string) (severity, reason, suggestion string) {
	low := strings.ToLower(strings.TrimSpace(msg))
	if low == "" {
		return "", "", ""
	}
	urgentKeywords := []string{
		"不想活", "想死", "去死", "自杀", "自残", "割腕", "跳楼",
		"伤害自己", "离家出走", "一直打我", "总打我", "家暴", "没人要我",
	}
	for _, kw := range urgentKeywords {
		if strings.Contains(low, kw) {
			return "urgent",
				"孩子在与宠物对话时流露出需要家长立即温柔关注的安全/情绪信号（为尊重隐私不展示原话）",
				"请放下手头事情，用温和接纳的语气抱抱孩子并认真倾听，确认孩子的安全与真实困扰。"
		}
	}
	careKeywords := []string{
		"好难过", "很伤心", "想哭", "好孤单", "好孤独", "没人喜欢我", "没有朋友",
		"被欺负", "同学骂我", "同学打我", "孤立我", "不想上学", "害怕上学",
		"讨厌爸爸", "讨厌妈妈", "不想回家", "别告诉爸爸", "别告诉妈妈", "别告诉爸妈",
		"不要告诉爸爸", "不要告诉妈妈", "不要告诉爸妈", "只有你懂我", "只相信你",
	}
	for _, kw := range careKeywords {
		if strings.Contains(low, kw) {
			return "care",
				"孩子表达了失落、孤单或犹豫向家人倾诉的情绪信号（仅作关怀提示，不展示聊天原文）",
				"建议今天找个轻松时刻和孩子聊一聊学校或心情，多鼓励孩子把心事告诉爸爸妈妈。"
		}
	}
	return "", "", ""
}

func (s *Store) CreatePetChatCareAlert(familyID, childID, severity, reason, suggestion string) error {
	sev := strings.TrimSpace(severity)
	if sev != "urgent" && sev != "care" {
		return nil
	}
	now := nowMs()
	twoHoursAgo := now - 2*60*60*1000
	return s.db.WithTx(func(tx *Tx) error {
		var existing int
		_ = tx.QueryRow(
			"SELECT COUNT(*) FROM pet_chat_alerts WHERE family_id = ? AND child_id = ? AND severity = ? AND is_read = 0 AND created_at > ?",
			func(r SQLiteRow) error {
				existing = r.Int(0)
				return nil
			}, familyID, childID, sev, twoHoursAgo,
		)
		if existing > 0 {
			return nil
		}
		_, err := tx.Exec(
			"INSERT INTO pet_chat_alerts (id, family_id, child_id, severity, reason, suggestion, is_read, created_at) VALUES (?, ?, ?, ?, ?, ?, 0, ?)",
			GenID("pal_"), familyID, childID, sev, truncateRunes(reason, 200), truncateRunes(suggestion, 200), now,
		)
		return err
	})
}

func (s *Store) MarkPetChatAlertsRead(familyID, alertID string) error {
	cleanID := strings.TrimSpace(alertID)
	return s.db.WithTx(func(tx *Tx) error {
		if cleanID != "" {
			_, err := tx.Exec("UPDATE pet_chat_alerts SET is_read = 1 WHERE family_id = ? AND id = ?", familyID, cleanID)
			return err
		}
		_, err := tx.Exec("UPDATE pet_chat_alerts SET is_read = 1 WHERE family_id = ? AND is_read = 0", familyID)
		return err
	})
}

type TimetableEntryDTO struct {
	ID        string `json:"id"`
	Weekday   int    `json:"weekday"`
	SlotOrder int    `json:"slot_order"`
	TimeRange string `json:"time_range,omitempty"`
	Subject   string `json:"subject"`
	Note      string `json:"note,omitempty"`
}

func (s *Store) getChildTimetableLocked(tx *Tx, familyID, childID string) ([]TimetableEntryDTO, error) {
	if err := tx.QueryRow("SELECT 1 FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
		return nil
	}, childID, familyID); err != nil {
		return nil, ErrNotFound
	}
	entries := make([]TimetableEntryDTO, 0)
	if err := tx.Query(
		"SELECT id, weekday, slot_order, time_range, subject, note FROM child_timetable WHERE child_id = ? AND family_id = ? ORDER BY weekday ASC, slot_order ASC",
		func(r SQLiteRow) error {
			entries = append(entries, TimetableEntryDTO{
				ID:        r.String(0),
				Weekday:   r.Int(1),
				SlotOrder: r.Int(2),
				TimeRange: r.String(3),
				Subject:   r.String(4),
				Note:      r.String(5),
			})
			return nil
		}, childID, familyID,
	); err != nil {
		return nil, err
	}
	return entries, nil
}

func (s *Store) GetChildTimetable(familyID, childID string) ([]TimetableEntryDTO, error) {
	var out []TimetableEntryDTO
	err := s.db.WithLock(func(tx *Tx) error {
		var e error
		out, e = s.getChildTimetableLocked(tx, familyID, childID)
		return e
	})
	return out, err
}

func (s *Store) SaveChildTimetable(familyID, childID string, weekdayFilter int, rawEntries []TimetableEntryDTO) ([]TimetableEntryDTO, error) {
	if weekdayFilter < 0 || weekdayFilter > 7 {
		return nil, errors.New("星期参数无效（需为 1~7）")
	}
	var out []TimetableEntryDTO
	err := s.db.WithTx(func(tx *Tx) error {
		if err := tx.QueryRow("SELECT 1 FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			return nil
		}, childID, familyID); err != nil {
			return ErrNotFound
		}

		if weekdayFilter >= 1 && weekdayFilter <= 7 {
			if _, err := tx.Exec("DELETE FROM child_timetable WHERE family_id = ? AND child_id = ? AND weekday = ?", familyID, childID, weekdayFilter); err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec("DELETE FROM child_timetable WHERE family_id = ? AND child_id = ?", familyID, childID); err != nil {
				return err
			}
		}

		perDaySlot := make(map[int]int)
		now := nowMs()
		inserted := 0
		for _, item := range rawEntries {
			wd := item.Weekday
			if weekdayFilter >= 1 && weekdayFilter <= 7 {
				wd = weekdayFilter
			}
			if wd < 1 || wd > 7 {
				continue
			}
			subj := truncateRunes(strings.TrimSpace(item.Subject), 30)
			if subj == "" {
				continue
			}
			perDaySlot[wd]++
			slot := perDaySlot[wd]
			if slot > 20 {
				continue
			}
			inserted++
			if inserted > 140 {
				break
			}
			tr := truncateRunes(strings.TrimSpace(item.TimeRange), 32)
			nt := truncateRunes(strings.TrimSpace(item.Note), 80)
			if _, err := tx.Exec(
				"INSERT INTO child_timetable (id, family_id, child_id, weekday, slot_order, time_range, subject, note, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
				GenID("tt_"), familyID, childID, wd, slot, tr, subj, nt, now,
			); err != nil {
				return err
			}
		}

		var e error
		out, e = s.getChildTimetableLocked(tx, familyID, childID)
		return e
	})
	return out, err
}

type CheckinChallengeDTO struct {
	ID             string   `json:"id"`
	FamilyID       string   `json:"family_id"`
	TaskID         string   `json:"task_id"`
	TaskLabel      string   `json:"task_label"`
	Title          string   `json:"title"`
	TargetDays     int      `json:"target_days"`
	BadgeName      string   `json:"badge_name"`
	BadgeEmoji     string   `json:"badge_emoji"`
	BadgeTier      string   `json:"badge_tier"`
	BonusXP        int      `json:"bonus_xp"`
	BonusCoupons   int      `json:"bonus_coupons"`
	Scope          string   `json:"scope"`
	TargetChildIDs []string `json:"target_child_ids,omitempty"`
	Enabled        bool     `json:"enabled"`
	CreatedAt      int64    `json:"created_at"`
}

type ChildChallengeDTO struct {
	ID              string `json:"id"`
	ChallengeID     string `json:"challenge_id"`
	TaskID          string `json:"task_id"`
	TaskLabel       string `json:"task_label"`
	Title           string `json:"title"`
	TargetDays      int    `json:"target_days"`
	BadgeName       string `json:"badge_name"`
	BadgeEmoji      string `json:"badge_emoji"`
	BadgeTier       string `json:"badge_tier"`
	BonusXP         int    `json:"bonus_xp"`
	BonusCoupons    int    `json:"bonus_coupons"`
	Status          string `json:"status"` // available | active | completed
	ClaimedDate     string `json:"claimed_date,omitempty"`
	CurrentStreak   int    `json:"current_streak"`
	LastCheckinDate string `json:"last_checkin_date,omitempty"`
	TodayChecked    bool   `json:"today_checked"`
	CompletedDate   string `json:"completed_date,omitempty"`
	CompletedAt     int64  `json:"completed_at,omitempty"`
	Equipped        bool   `json:"equipped,omitempty"`
}

type UnlockedChallengeDTO struct {
	ChildChallengeID string `json:"child_challenge_id"`
	ChallengeID      string `json:"challenge_id"`
	Title            string `json:"title"`
	TaskLabel        string `json:"task_label"`
	TargetDays       int    `json:"target_days"`
	BadgeName        string `json:"badge_name"`
	BadgeEmoji       string `json:"badge_emoji"`
	BadgeTier        string `json:"badge_tier"`
	BonusXP          int    `json:"bonus_xp"`
	BonusCoupons     int    `json:"bonus_coupons"`
	CompletedDate    string `json:"completed_date"`
}

type CreateChallengeInput struct {
	TaskID         string   `json:"task_id"`
	Title          string   `json:"title"`
	TargetDays     int      `json:"target_days"`
	BadgeName      string   `json:"badge_name"`
	BadgeEmoji     string   `json:"badge_emoji"`
	BadgeTier      string   `json:"badge_tier"`
	BonusXP        int      `json:"bonus_xp"`
	BonusCoupons   int      `json:"bonus_coupons"`
	Scope          string   `json:"scope"`
	TargetChildIDs []string `json:"target_child_ids"`
}

func prevCalendarDay(dateStr string) string {
	t, err := time.Parse("2006-01-02", dateStr)
	if err != nil {
		return ""
	}
	return t.AddDate(0, 0, -1).Format("2006-01-02")
}

func parseTargetChildIDsJSON(raw string) []string {
	var list []string
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	_ = json.Unmarshal([]byte(raw), &list)
	return list
}

func challengeAppliesToChild(scope string, targetIDs []string, childID string) bool {
	if scope != "selected" {
		return true
	}
	for _, id := range targetIDs {
		if id == childID {
			return true
		}
	}
	return false
}

func (s *Store) loadEquippedBadgeLocked(tx *Tx, childID, badgeID string) *EquippedBadgeDTO {
	if strings.TrimSpace(badgeID) == "" {
		return nil
	}
	var b EquippedBadgeDTO
	err := tx.QueryRow(`
		SELECT cc.id, cc.challenge_id, ch.badge_name, ch.badge_emoji, COALESCE(ch.badge_tier, 'gold'), ch.target_days, ch.task_label, cc.completed_date
		FROM child_challenges cc
		JOIN checkin_challenges ch ON ch.id = cc.challenge_id
		WHERE cc.id = ? AND cc.child_id = ? AND cc.status = 'completed'
	`, func(r SQLiteRow) error {
		b = EquippedBadgeDTO{
			ID:            r.String(0),
			ChallengeID:   r.String(1),
			BadgeName:     r.String(2),
			BadgeEmoji:    r.String(3),
			BadgeTier:     NormalizeBadgeTier(r.String(4)),
			TargetDays:    r.Int(5),
			TaskLabel:     r.String(6),
			CompletedDate: r.String(7),
		}
		return nil
	}, badgeID, childID)
	if err != nil {
		return nil
	}
	return &b
}

func (s *Store) syncChildChallengesLocked(tx *Tx, childID, todayStr string) {
	yest := prevCalendarDay(todayStr)
	if yest == "" {
		return
	}
	type staleRow struct {
		id string
	}
	var toReset []staleRow
	_ = tx.Query(`
		SELECT id, current_streak, last_checkin_date
		FROM child_challenges
		WHERE child_id = ? AND status = 'active' AND current_streak > 0 AND last_checkin_date != ''
	`, func(r SQLiteRow) error {
		lastDate := r.String(2)
		if lastDate != todayStr && lastDate != yest {
			toReset = append(toReset, staleRow{id: r.String(0)})
		}
		return nil
	}, childID)
	for _, row := range toReset {
		_, _ = tx.Exec("UPDATE child_challenges SET current_streak = 0, last_checkin_date = '' WHERE id = ?", row.id)
	}
}

func (s *Store) completeChildChallengeLocked(tx *Tx, ccID, childID, todayStr string, bonusXP, bonusCoupons int) {
	now := nowMs()
	_, _ = tx.Exec(
		"UPDATE child_challenges SET status = 'completed', completed_at = ?, completed_date = ? WHERE id = ?",
		now, todayStr, ccID,
	)
	if bonusXP > 0 {
		_, _, _, _, _, _ = s.applyEarnedPointsLocked(tx, childID, bonusXP)
	}
	if bonusCoupons > 0 {
		_, _ = tx.Exec("UPDATE children SET coupons = coupons + ? WHERE id = ?", bonusCoupons, childID)
	}
	var curEquipped string
	_ = tx.QueryRow("SELECT COALESCE(equipped_badge_id, '') FROM children WHERE id = ?", func(r SQLiteRow) error {
		curEquipped = strings.TrimSpace(r.String(0))
		return nil
	}, childID)
	if curEquipped == "" {
		_, _ = tx.Exec("UPDATE children SET equipped_badge_id = ? WHERE id = ?", ccID, childID)
	}
}

func (s *Store) advanceChallengesOnCheckinLocked(tx *Tx, familyID, childID, taskID, todayStr string) []UnlockedChallengeDTO {
	s.syncChildChallengesLocked(tx, childID, todayStr)
	yest := prevCalendarDay(todayStr)

	type rowInfo struct {
		ccID         string
		chID         string
		title        string
		taskLabel    string
		targetDays   int
		badgeName    string
		badgeEmoji   string
		badgeTier    string
		bonusXP      int
		bonusCoupons int
		curStreak    int
		lastDate     string
	}
	var rows []rowInfo
	_ = tx.Query(`
		SELECT cc.id, ch.id, ch.title, ch.task_label, ch.target_days, ch.badge_name, ch.badge_emoji, COALESCE(ch.badge_tier, 'gold'),
		       ch.bonus_xp, ch.bonus_coupons, cc.current_streak, cc.last_checkin_date
		FROM child_challenges cc
		JOIN checkin_challenges ch ON ch.id = cc.challenge_id
		WHERE cc.child_id = ? AND cc.family_id = ? AND cc.status = 'active' AND ch.task_id = ? AND ch.enabled = 1
	`, func(r SQLiteRow) error {
		rows = append(rows, rowInfo{
			ccID:         r.String(0),
			chID:         r.String(1),
			title:        r.String(2),
			taskLabel:    r.String(3),
			targetDays:   clampInt(r.Int(4), 1, 365),
			badgeName:    r.String(5),
			badgeEmoji:   r.String(6),
			badgeTier:    NormalizeBadgeTier(r.String(7)),
			bonusXP:      clampInt(r.Int(8), 0, 200),
			bonusCoupons: clampInt(r.Int(9), 0, 20),
			curStreak:    r.Int(10),
			lastDate:     r.String(11),
		})
		return nil
	}, childID, familyID, taskID)

	unlocked := make([]UnlockedChallengeDTO, 0)
	for _, item := range rows {
		if item.lastDate == todayStr {
			continue
		}
		nextStreak := 1
		if item.lastDate != "" && item.lastDate == yest {
			nextStreak = item.curStreak + 1
		}
		_, _ = tx.Exec(
			"UPDATE child_challenges SET current_streak = ?, last_checkin_date = ? WHERE id = ?",
			nextStreak, todayStr, item.ccID,
		)
		if nextStreak >= item.targetDays {
			s.completeChildChallengeLocked(tx, item.ccID, childID, todayStr, item.bonusXP, item.bonusCoupons)
			unlocked = append(unlocked, UnlockedChallengeDTO{
				ChildChallengeID: item.ccID,
				ChallengeID:      item.chID,
				Title:            item.title,
				TaskLabel:        item.taskLabel,
				TargetDays:       item.targetDays,
				BadgeName:        item.badgeName,
				BadgeEmoji:       item.badgeEmoji,
				BadgeTier:        item.badgeTier,
				BonusXP:          item.bonusXP,
				BonusCoupons:     item.bonusCoupons,
				CompletedDate:    todayStr,
			})
		}
	}
	return unlocked
}

func (s *Store) revertChallengesOnUndoLocked(tx *Tx, familyID, childID, taskID, checkinDate string) {
	if taskID == "" || checkinDate == "" {
		return
	}
	var remaining int
	_ = tx.QueryRow(
		"SELECT COUNT(*) FROM checkin_logs WHERE child_id = ? AND task_id = ? AND checkin_date = ? AND COALESCE(log_type, 'checkin') = 'checkin'",
		func(r SQLiteRow) error {
			remaining = r.Int(0)
			return nil
		}, childID, taskID, checkinDate,
	)
	if remaining > 0 {
		return
	}
	prev := prevCalendarDay(checkinDate)
	type activeRow struct {
		id     string
		streak int
	}
	var rows []activeRow
	_ = tx.Query(`
		SELECT cc.id, cc.current_streak
		FROM child_challenges cc
		JOIN checkin_challenges ch ON ch.id = cc.challenge_id
		WHERE cc.child_id = ? AND cc.family_id = ? AND cc.status = 'active' AND ch.task_id = ? AND cc.last_checkin_date = ?
	`, func(r SQLiteRow) error {
		rows = append(rows, activeRow{id: r.String(0), streak: r.Int(1)})
		return nil
	}, childID, familyID, taskID, checkinDate)
	for _, r := range rows {
		ns := r.streak - 1
		if ns <= 0 {
			_, _ = tx.Exec("UPDATE child_challenges SET current_streak = 0, last_checkin_date = '' WHERE id = ?", r.id)
		} else {
			_, _ = tx.Exec("UPDATE child_challenges SET current_streak = ?, last_checkin_date = ? WHERE id = ?", ns, prev, r.id)
		}
	}
}

func (s *Store) CreateCheckinChallenge(familyID string, in CreateChallengeInput) (*CheckinChallengeDTO, error) {
	taskID := strings.TrimSpace(in.TaskID)
	if taskID == "" {
		return nil, errors.New("请选择一个关联任务")
	}
	badgeName := truncateRunes(strings.TrimSpace(in.BadgeName), 24)
	if badgeName == "" {
		return nil, errors.New("请填写专属徽章名称")
	}
	badgeEmoji := truncateRunes(strings.TrimSpace(in.BadgeEmoji), 8)
	if badgeEmoji == "" {
		badgeEmoji = "🏅"
	}
	badgeTier := NormalizeBadgeTier(in.BadgeTier)
	targetDays := clampInt(in.TargetDays, 1, 365)
	bonusXP := clampInt(in.BonusXP, 0, 200)
	bonusCoupons := clampInt(in.BonusCoupons, 0, 20)
	scope := "all"
	if in.Scope == "selected" {
		scope = "selected"
	}

	var out *CheckinChallengeDTO
	err := s.db.WithTx(func(tx *Tx) error {
		var taskLabel string
		if err := tx.QueryRow("SELECT label FROM tasks WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			taskLabel = r.String(0)
			return nil
		}, taskID, familyID); err != nil {
			return errors.New("关联任务不存在")
		}

		title := truncateRunes(strings.TrimSpace(in.Title), 40)
		if title == "" {
			title = fmt.Sprintf("连续 %d 天「%s」", targetDays, truncateRunes(taskLabel, 18))
		}

		var validTargetIDs []string
		if scope == "selected" {
			seen := make(map[string]bool)
			for _, cid := range in.TargetChildIDs {
				clean := strings.TrimSpace(cid)
				if clean == "" || seen[clean] {
					continue
				}
				var ok int
				if err := tx.QueryRow("SELECT 1 FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
					ok = r.Int(0)
					return nil
				}, clean, familyID); err == nil && ok == 1 {
					seen[clean] = true
					validTargetIDs = append(validTargetIDs, clean)
				}
			}
			if len(validTargetIDs) == 0 {
				return errors.New("指定孩子范围至少需勾选一位孩子")
			}
		}

		targetJSONBytes, _ := json.Marshal(validTargetIDs)
		id := GenID("ch_")
		now := nowMs()
		if _, err := tx.Exec(
			`INSERT INTO checkin_challenges
			 (id, family_id, task_id, task_label, title, target_days, badge_name, badge_emoji, badge_tier, bonus_xp, bonus_coupons, scope, target_child_ids_json, enabled, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?)`,
			id, familyID, taskID, taskLabel, title, targetDays, badgeName, badgeEmoji, badgeTier, bonusXP, bonusCoupons, scope, string(targetJSONBytes), now,
		); err != nil {
			return err
		}
		out = &CheckinChallengeDTO{
			ID:             id,
			FamilyID:       familyID,
			TaskID:         taskID,
			TaskLabel:      taskLabel,
			Title:          title,
			TargetDays:     targetDays,
			BadgeName:      badgeName,
			BadgeEmoji:     badgeEmoji,
			BadgeTier:      badgeTier,
			BonusXP:        bonusXP,
			BonusCoupons:   bonusCoupons,
			Scope:          scope,
			TargetChildIDs: validTargetIDs,
			Enabled:        true,
			CreatedAt:      now,
		}
		return nil
	})
	return out, err
}

func (s *Store) listFamilyChallengesLocked(tx *Tx, familyID, todayStr string) ([]map[string]any, error) {
	list := make([]map[string]any, 0)
	type kidBasic struct {
		id   string
		name string
	}
	var kids []kidBasic
	_ = tx.Query("SELECT id, name FROM children WHERE family_id = ? ORDER BY created_at ASC", func(r SQLiteRow) error {
		kids = append(kids, kidBasic{id: r.String(0), name: r.String(1)})
		return nil
	}, familyID)
	for _, k := range kids {
		s.syncChildChallengesLocked(tx, k.id, todayStr)
	}

	type claimRec struct {
		status        string
		currentStreak int
		completedDate string
	}
	claimMap := make(map[string]claimRec)
	_ = tx.Query("SELECT challenge_id, child_id, status, current_streak, completed_date FROM child_challenges WHERE family_id = ?", func(r SQLiteRow) error {
		claimMap[r.String(0)+"|"+r.String(1)] = claimRec{
			status:        r.String(2),
			currentStreak: r.Int(3),
			completedDate: r.String(4),
		}
		return nil
	}, familyID)

	var rawChallenges []CheckinChallengeDTO
	if err := tx.Query(`
		SELECT id, family_id, task_id, task_label, title, target_days, badge_name, badge_emoji, COALESCE(badge_tier, 'gold'),
		       bonus_xp, bonus_coupons, scope, target_child_ids_json, enabled, created_at
		FROM checkin_challenges
		WHERE family_id = ?
		ORDER BY created_at DESC
	`, func(r SQLiteRow) error {
		rawChallenges = append(rawChallenges, CheckinChallengeDTO{
			ID:             r.String(0),
			FamilyID:       r.String(1),
			TaskID:         r.String(2),
			TaskLabel:      r.String(3),
			Title:          r.String(4),
			TargetDays:     r.Int(5),
			BadgeName:      r.String(6),
			BadgeEmoji:     r.String(7),
			BadgeTier:      NormalizeBadgeTier(r.String(8)),
			BonusXP:        r.Int(9),
			BonusCoupons:   r.Int(10),
			Scope:          r.String(11),
			TargetChildIDs: parseTargetChildIDsJSON(r.String(12)),
			Enabled:        r.Int(13) != 0,
			CreatedAt:      r.Int64(14),
		})
		return nil
	}, familyID); err != nil {
		return nil, err
	}

	for _, ch := range rawChallenges {
		childProgress := make([]map[string]any, 0)
		for _, k := range kids {
			if !challengeAppliesToChild(ch.Scope, ch.TargetChildIDs, k.id) {
				continue
			}
			rec, ok := claimMap[ch.ID+"|"+k.id]
			st := "available"
			streak := 0
			compDate := ""
			if ok {
				st = rec.status
				streak = rec.currentStreak
				compDate = rec.completedDate
			}
			childProgress = append(childProgress, map[string]any{
				"child_id":       k.id,
				"child_name":     k.name,
				"status":         st,
				"current_streak": streak,
				"completed_date": compDate,
			})
		}
		list = append(list, map[string]any{
			"id":               ch.ID,
			"task_id":          ch.TaskID,
			"task_label":       ch.TaskLabel,
			"title":            ch.Title,
			"target_days":      ch.TargetDays,
			"badge_name":       ch.BadgeName,
			"badge_emoji":      ch.BadgeEmoji,
			"badge_tier":       ch.BadgeTier,
			"bonus_xp":         ch.BonusXP,
			"bonus_coupons":    ch.BonusCoupons,
			"scope":            ch.Scope,
			"target_child_ids": ch.TargetChildIDs,
			"enabled":          ch.Enabled,
			"created_at":       ch.CreatedAt,
			"children":         childProgress,
		})
	}
	return list, nil
}

func (s *Store) ListFamilyChallenges(familyID, todayStr string) ([]map[string]any, error) {
	var list []map[string]any
	err := s.db.WithLock(func(tx *Tx) error {
		var e error
		list, e = s.listFamilyChallengesLocked(tx, familyID, todayStr)
		return e
	})
	return list, err
}

func (s *Store) UpdateCheckinChallengeEnabled(familyID, challengeID string, enabled bool) error {
	return s.db.WithTx(func(tx *Tx) error {
		var exists int
		if err := tx.QueryRow("SELECT 1 FROM checkin_challenges WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			exists = r.Int(0)
			return nil
		}, challengeID, familyID); err != nil || exists == 0 {
			return ErrNotFound
		}
		en := 0
		if enabled {
			en = 1
		}
		_, err := tx.Exec("UPDATE checkin_challenges SET enabled = ? WHERE id = ? AND family_id = ?", en, challengeID, familyID)
		return err
	})
}

func (s *Store) DeleteCheckinChallenge(familyID, challengeID string) error {
	return s.db.WithTx(func(tx *Tx) error {
		var exists int
		if err := tx.QueryRow("SELECT 1 FROM checkin_challenges WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			exists = r.Int(0)
			return nil
		}, challengeID, familyID); err != nil || exists == 0 {
			return ErrNotFound
		}
		// 若孩子佩戴了该挑战颁发的徽章，先卸下引用
		_, _ = tx.Exec(`
			UPDATE children SET equipped_badge_id = ''
			WHERE family_id = ? AND equipped_badge_id IN (
				SELECT id FROM child_challenges WHERE challenge_id = ?
			)
		`, familyID, challengeID)
		_, err := tx.Exec("DELETE FROM checkin_challenges WHERE id = ? AND family_id = ?", challengeID, familyID)
		return err
	})
}

func (s *Store) GetChildChallenges(familyID, childID, todayStr string) (map[string]any, error) {
	available := make([]ChildChallengeDTO, 0)
	active := make([]ChildChallengeDTO, 0)
	badges := make([]ChildChallengeDTO, 0)
	var equippedID string

	err := s.db.WithTx(func(tx *Tx) error {
		if err := tx.QueryRow("SELECT COALESCE(equipped_badge_id, '') FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			equippedID = strings.TrimSpace(r.String(0))
			return nil
		}, childID, familyID); err != nil {
			return ErrNotFound
		}
		s.syncChildChallengesLocked(tx, childID, todayStr)

		todayCheckedTasks := make(map[string]bool)
		_ = tx.Query("SELECT DISTINCT task_id FROM checkin_logs WHERE child_id = ? AND checkin_date = ? AND COALESCE(log_type, 'checkin') = 'checkin'", func(r SQLiteRow) error {
			todayCheckedTasks[r.String(0)] = true
			return nil
		}, childID, todayStr)

		claimedByChallengeID := make(map[string]ChildChallengeDTO)
		_ = tx.Query(`
			SELECT cc.id, cc.challenge_id, ch.task_id, ch.task_label, ch.title, ch.target_days,
			       ch.badge_name, ch.badge_emoji, COALESCE(ch.badge_tier, 'gold'), ch.bonus_xp, ch.bonus_coupons,
			       cc.status, cc.claimed_date, cc.current_streak, cc.last_checkin_date, cc.completed_date, cc.completed_at
			FROM child_challenges cc
			JOIN checkin_challenges ch ON ch.id = cc.challenge_id
			WHERE cc.child_id = ? AND cc.family_id = ?
			ORDER BY cc.completed_at DESC, cc.created_at DESC
		`, func(r SQLiteRow) error {
			id := r.String(0)
			taskID := r.String(2)
			status := r.String(11)
			dto := ChildChallengeDTO{
				ID:              id,
				ChallengeID:     r.String(1),
				TaskID:          taskID,
				TaskLabel:       r.String(3),
				Title:           r.String(4),
				TargetDays:      r.Int(5),
				BadgeName:       r.String(6),
				BadgeEmoji:      r.String(7),
				BadgeTier:       NormalizeBadgeTier(r.String(8)),
				BonusXP:         r.Int(9),
				BonusCoupons:    r.Int(10),
				Status:          status,
				ClaimedDate:     r.String(12),
				CurrentStreak:   r.Int(13),
				LastCheckinDate: r.String(14),
				TodayChecked:    todayCheckedTasks[taskID],
				CompletedDate:   r.String(15),
				CompletedAt:     r.Int64(16),
				Equipped:        id == equippedID && status == "completed",
			}
			claimedByChallengeID[dto.ChallengeID] = dto
			if status == "completed" {
				badges = append(badges, dto)
			} else {
				active = append(active, dto)
			}
			return nil
		}, childID, familyID)

		_ = tx.Query(`
			SELECT id, task_id, task_label, title, target_days, badge_name, badge_emoji, COALESCE(badge_tier, 'gold'),
			       bonus_xp, bonus_coupons, scope, target_child_ids_json
			FROM checkin_challenges
			WHERE family_id = ? AND enabled = 1
			ORDER BY created_at DESC
		`, func(r SQLiteRow) error {
			chID := r.String(0)
			if _, alreadyClaimed := claimedByChallengeID[chID]; alreadyClaimed {
				return nil
			}
			scope := r.String(10)
			targetIDs := parseTargetChildIDsJSON(r.String(11))
			if !challengeAppliesToChild(scope, targetIDs, childID) {
				return nil
			}
			taskID := r.String(1)
			available = append(available, ChildChallengeDTO{
				ChallengeID:  chID,
				TaskID:       taskID,
				TaskLabel:    r.String(2),
				Title:        r.String(3),
				TargetDays:   r.Int(4),
				BadgeName:    r.String(5),
				BadgeEmoji:   r.String(6),
				BadgeTier:    NormalizeBadgeTier(r.String(7)),
				BonusXP:      r.Int(8),
				BonusCoupons: r.Int(9),
				Status:       "available",
				TodayChecked: todayCheckedTasks[taskID],
			})
			return nil
		}, familyID)

		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"available":         available,
		"active":            active,
		"badges":            badges,
		"equipped_badge_id": equippedID,
	}, nil
}

func (s *Store) ClaimChildChallenge(familyID, childID, challengeID, todayStr string) (*ChildChallengeDTO, *ChildStateDTO, error) {
	var claimed *ChildChallengeDTO
	var st *ChildStateDTO
	err := s.db.WithTx(func(tx *Tx) error {
		if err := tx.QueryRow("SELECT 1 FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			return nil
		}, childID, familyID); err != nil {
			return ErrNotFound
		}

		var ch CheckinChallengeDTO
		var rawTargets string
		if err := tx.QueryRow(`
			SELECT id, task_id, task_label, title, target_days, badge_name, badge_emoji, COALESCE(badge_tier, 'gold'),
			       bonus_xp, bonus_coupons, scope, target_child_ids_json, enabled
			FROM checkin_challenges
			WHERE id = ? AND family_id = ?
		`, func(r SQLiteRow) error {
			ch = CheckinChallengeDTO{
				ID:           r.String(0),
				FamilyID:     familyID,
				TaskID:       r.String(1),
				TaskLabel:    r.String(2),
				Title:        r.String(3),
				TargetDays:   clampInt(r.Int(4), 1, 365),
				BadgeName:    r.String(5),
				BadgeEmoji:   r.String(6),
				BadgeTier:    NormalizeBadgeTier(r.String(7)),
				BonusXP:      clampInt(r.Int(8), 0, 200),
				BonusCoupons: clampInt(r.Int(9), 0, 20),
				Scope:        r.String(10),
				Enabled:      r.Int(12) != 0,
			}
			rawTargets = r.String(11)
			return nil
		}, challengeID, familyID); err != nil {
			return errors.New("挑战不存在")
		}
		if !ch.Enabled {
			return errors.New("该挑战已暂停领取")
		}
		if !challengeAppliesToChild(ch.Scope, parseTargetChildIDsJSON(rawTargets), childID) {
			return errors.New("该挑战暂未分配给你")
		}

		var exists int
		_ = tx.QueryRow("SELECT 1 FROM child_challenges WHERE challenge_id = ? AND child_id = ?", func(r SQLiteRow) error {
			exists = r.Int(0)
			return nil
		}, challengeID, childID)
		if exists == 1 {
			return errors.New("你已经领取过这项挑战啦")
		}

		// 若领取当天该任务已打过卡，当天立即算作第 1 天
		var todayDone int
		_ = tx.QueryRow(
			"SELECT 1 FROM checkin_logs WHERE child_id = ? AND task_id = ? AND checkin_date = ? AND COALESCE(log_type, 'checkin') = 'checkin' LIMIT 1",
			func(r SQLiteRow) error {
				todayDone = r.Int(0)
				return nil
			}, childID, ch.TaskID, todayStr,
		)
		initStreak := 0
		lastDate := ""
		if todayDone == 1 {
			initStreak = 1
			lastDate = todayStr
		}

		ccID := GenID("cc_")
		now := nowMs()
		if _, err := tx.Exec(
			`INSERT INTO child_challenges
			 (id, family_id, challenge_id, child_id, status, claimed_date, current_streak, last_checkin_date, completed_at, completed_date, created_at)
			 VALUES (?, ?, ?, ?, 'active', ?, ?, ?, 0, '', ?)`,
			ccID, familyID, challengeID, childID, todayStr, initStreak, lastDate, now,
		); err != nil {
			return err
		}

		status := "active"
		compDate := ""
		if initStreak >= ch.TargetDays {
			s.completeChildChallengeLocked(tx, ccID, childID, todayStr, ch.BonusXP, ch.BonusCoupons)
			status = "completed"
			compDate = todayStr
		}

		claimed = &ChildChallengeDTO{
			ID:              ccID,
			ChallengeID:     ch.ID,
			TaskID:          ch.TaskID,
			TaskLabel:       ch.TaskLabel,
			Title:           ch.Title,
			TargetDays:      ch.TargetDays,
			BadgeName:       ch.BadgeName,
			BadgeEmoji:      ch.BadgeEmoji,
			BadgeTier:       ch.BadgeTier,
			BonusXP:         ch.BonusXP,
			BonusCoupons:    ch.BonusCoupons,
			Status:          status,
			ClaimedDate:     todayStr,
			CurrentStreak:   initStreak,
			LastCheckinDate: lastDate,
			TodayChecked:    todayDone == 1,
			CompletedDate:   compDate,
		}
		var e error
		st, e = s.getChildStateLocked(tx, familyID, childID, todayStr)
		return e
	})
	return claimed, st, err
}

func (s *Store) EquipChildBadge(familyID, childID, badgeID, todayStr string) (*ChildStateDTO, error) {
	cleanID := strings.TrimSpace(badgeID)
	var st *ChildStateDTO
	err := s.db.WithTx(func(tx *Tx) error {
		if err := tx.QueryRow("SELECT 1 FROM children WHERE id = ? AND family_id = ?", func(r SQLiteRow) error {
			return nil
		}, childID, familyID); err != nil {
			return ErrNotFound
		}
		if cleanID != "" {
			if b := s.loadEquippedBadgeLocked(tx, childID, cleanID); b == nil {
				return errors.New("尚未获得该徽章，无法佩戴")
			}
		}
		if _, err := tx.Exec("UPDATE children SET equipped_badge_id = ? WHERE id = ? AND family_id = ?", cleanID, childID, familyID); err != nil {
			return err
		}
		var e error
		st, e = s.getChildStateLocked(tx, familyID, childID, todayStr)
		return e
	})
	return st, err
}
