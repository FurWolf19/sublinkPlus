package models

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"sublink/database"
)

// 节点乱序是订阅级开关，默认关闭。字段名、JSON 键和默认值属于前后端契约，
// 用反射固定下来，避免实现时改名导致前端静默失效。
func TestSubcriptionShuffleNodesFieldContract(t *testing.T) {
	field, ok := reflect.TypeOf(Subcription{}).FieldByName("ShuffleNodes")
	if !ok {
		t.Fatal("Subcription.ShuffleNodes 字段不存在")
	}
	if field.Type.Kind() != reflect.Bool {
		t.Fatalf("ShuffleNodes 类型 = %s, 期望 bool", field.Type.Kind())
	}
	if tag := field.Tag.Get("json"); tag != "ShuffleNodes" {
		t.Fatalf("ShuffleNodes json tag = %q, 期望 %q", tag, "ShuffleNodes")
	}
	if tag := field.Tag.Get("gorm"); !strings.Contains(tag, "default:false") {
		t.Fatalf("ShuffleNodes gorm tag = %q, 期望包含 default:false", tag)
	}
}

func shuffleFixtureSub(t *testing.T, name, group string, nodeCount int) *Subcription {
	t.Helper()

	for i := 0; i < nodeCount; i++ {
		link := fmt.Sprintf("ss://%s@127.0.0.1:%d#%s-node-%d",
			base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("aes-256-gcm:pass-%s-%d", name, i))),
			10000+i, name, i)
		node := &Node{
			Name:     fmt.Sprintf("%s-node-%d", name, i),
			LinkName: fmt.Sprintf("%s-node-%d", name, i),
			Link:     link,
			LinkHash: fmt.Sprintf("%x", sha256.Sum256([]byte(link))),
			Group:    group,
		}
		if err := database.DB.Create(node).Error; err != nil {
			t.Fatalf("create node %d: %v", i, err)
		}
	}

	sub := &Subcription{Name: name, Config: "{}"}
	if err := sub.Add(); err != nil {
		t.Fatalf("add subscription: %v", err)
	}
	if err := sub.AddGroups([]string{group}); err != nil {
		t.Fatalf("add subscription group: %v", err)
	}
	return sub
}

func hasColumn(t *testing.T, table, column string) bool {
	t.Helper()

	rows, err := database.DB.Raw(fmt.Sprintf("PRAGMA table_info(%s)", table)).Rows()
	if err != nil {
		t.Fatalf("inspect %s columns: %v", table, err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			cid       int
			name      string
			columnTyp string
			notNull   int
			defaultV  any
			pk        int
		)
		if err := rows.Scan(&cid, &name, &columnTyp, &notNull, &defaultV, &pk); err != nil {
			t.Fatalf("scan %s column: %v", table, err)
		}
		if name == column {
			return true
		}
	}
	return false
}

func enableShuffleColumn(t *testing.T, subID int, enabled bool) {
	t.Helper()

	if !hasColumn(t, "subcriptions", "shuffle_nodes") {
		if err := database.DB.Exec("ALTER TABLE subcriptions ADD COLUMN shuffle_nodes numeric NOT NULL DEFAULT 0").Error; err != nil {
			t.Fatalf("add shuffle_nodes column: %v", err)
		}
	}
	value := 0
	if enabled {
		value = 1
	}
	if err := database.DB.Exec("UPDATE subcriptions SET shuffle_nodes = ? WHERE id = ?", value, subID).Error; err != nil {
		t.Fatalf("set shuffle_nodes: %v", err)
	}
	// 订阅缓存里是开启前的旧快照，必须让 Find 回源。
	subcriptionCache.Delete(subID)
}

func nodeNameOrder(nodes []Node) []string {
	names := make([]string, len(nodes))
	for i, node := range nodes {
		names[i] = node.Name
	}
	return names
}

func sameNames(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	seen := make(map[string]int, len(left))
	for _, name := range left {
		seen[name]++
	}
	for _, name := range right {
		seen[name]--
		if seen[name] < 0 {
			return false
		}
	}
	return true
}

// 开关打开后，GetSub 每次都要重新打乱顺序，且不能增删节点。
// 实现缺失时顺序恒定，本用例失败。
func TestGetSubShufflesNodesEveryRequestWhenEnabled(t *testing.T) {
	setupSubcriptionCopyTestDB(t)

	sub := shuffleFixtureSub(t, "shuffle-on", "shuffle-on-group", 8)
	enableShuffleColumn(t, sub.ID, true)

	var loaded Subcription
	loaded.ID = sub.ID
	if err := loaded.Find(); err != nil {
		t.Fatalf("reload subscription: %v", err)
	}
	if err := loaded.GetSub("clash"); err != nil {
		t.Fatalf("get sub baseline: %v", err)
	}
	baseline := nodeNameOrder(loaded.Nodes)
	if len(baseline) != 8 {
		t.Fatalf("baseline nodes = %d, want 8", len(baseline))
	}

	variations := 0
	for i := 0; i < 30; i++ {
		if err := loaded.GetSub("clash"); err != nil {
			t.Fatalf("get sub iteration %d: %v", i, err)
		}
		got := nodeNameOrder(loaded.Nodes)
		if !sameNames(baseline, got) {
			t.Fatalf("shuffle changed node set: %v -> %v", baseline, got)
		}
		if strings.Join(baseline, "|") != strings.Join(got, "|") {
			variations++
		}
	}
	if variations == 0 {
		t.Fatalf("30 次请求顺序完全相同：ShuffleNodes 未生效 (%v)", baseline)
	}
}

// 默认关闭时顺序必须保持稳定，避免升级后所有订阅的节点顺序突然变化。
func TestGetSubKeepsNodeOrderWhenShuffleDisabled(t *testing.T) {
	setupSubcriptionCopyTestDB(t)

	sub := shuffleFixtureSub(t, "shuffle-off", "shuffle-off-group", 6)
	enableShuffleColumn(t, sub.ID, false)

	var loaded Subcription
	loaded.ID = sub.ID
	if err := loaded.Find(); err != nil {
		t.Fatalf("reload subscription: %v", err)
	}
	if err := loaded.GetSub("clash"); err != nil {
		t.Fatalf("get sub baseline: %v", err)
	}
	baseline := nodeNameOrder(loaded.Nodes)

	for i := 0; i < 10; i++ {
		if err := loaded.GetSub("clash"); err != nil {
			t.Fatalf("get sub iteration %d: %v", i, err)
		}
		if got := nodeNameOrder(loaded.Nodes); strings.Join(baseline, "|") != strings.Join(got, "|") {
			t.Fatalf("关闭乱序后顺序发生变化: %v -> %v", baseline, got)
		}
	}
}

// 命名计划必须基于最终输出顺序，否则 $Index 与客户端看到的节点序号不一致。
// 乱序实现若放在命名之后，本用例会在启用开关时失败。
func TestShuffleKeepsIndexPlaceholdersAlignedWithOutputOrder(t *testing.T) {
	setupSubcriptionCopyTestDB(t)

	sub := shuffleFixtureSub(t, "shuffle-index", "shuffle-index-group", 8)
	enableShuffleColumn(t, sub.ID, true)

	var loaded Subcription
	loaded.ID = sub.ID
	if err := loaded.Find(); err != nil {
		t.Fatalf("reload subscription: %v", err)
	}
	if err := loaded.GetSub("clash"); err != nil {
		t.Fatalf("get sub: %v", err)
	}

	plan := BuildNodeNamePlan(loaded.Nodes, "", "$Name-$Index", nil)
	for index, node := range loaded.Nodes {
		want := fmt.Sprintf("%s-%d", node.LinkName, index+1)
		if got := plan.NodeNameAt(index, node.ID); got != want {
			t.Fatalf("第 %d 个节点的名称 = %q, 期望 %q（索引必须跟随最终输出顺序）", index, got, want)
		}
	}
}
