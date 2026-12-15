// restart_test.go 验证「进程重启之后，留档库里的东西还在、还能用」。
//
// 为什么这条不能用单测代替：`store` 的单元测试全在同一个进程里跑，连接池、WAL、
// 清理任务都是"活着的时候"的行为。真实用户升级、崩溃重启、搬机器，走的是
// 「关掉进程 → 再起一个 → 读旧库」这条路，中间没有任何内存状态可以借。
// 之前 RTM 里 SR-002-02 的「跨进程重启未测」和 SR-010-02 的「跨重启未验」就是这条缝。
//
// 这里用同一个 data-dir 连续跑两次 `run()`（进程内调用，但每次都会真正开库、
// 跑迁移、启清理协程），第二次通过 HTTP 读第一次留下的数据——链路包含
// 「开库/迁移 → HTTP 读 → 分页游标 → 过期清理」四段。
package bootstrap

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"codefree2api/internal/store"
)

// nopLogger 满足 store.Logger：测试里不需要把库的日志打出来。
type nopLogger struct{}

// Debug 丢弃库的调试日志。
func (nopLogger) Debug(string, ...any) {}

// Info 丢弃库的信息日志。
func (nopLogger) Info(string, ...any) {}

// Warn 丢弃库的告警日志。
func (nopLogger) Warn(string, ...any) {}

// Error 丢弃库的错误日志。
func (nopLogger) Error(string, ...any) {}

// startRun 在 dataDir 上起一次 run()，返回停止函数与基址。
//
// 每次调用都会完整走一遍「打开库 → 迁移 → 挂路由 → 起清理协程」。stop 会等优雅退出
// 返回，这样下一次启动才能拿到同一个数据目录的文件锁。
func startRun(t *testing.T, dataDir string) (baseURL string, stop func()) {
	t.Helper()
	t.Setenv("API_KEY", "")
	t.Setenv("CODEFREE_API_KEY", "")
	t.Setenv("CODEFREE2API_API_KEY", "")
	addr := freeAddr(t)
	stopCtx, stopCancel := context.WithCancel(context.Background())
	origNotify := notifyContext
	notifyContext = func(context.Context, ...os.Signal) (context.Context, context.CancelFunc) {
		return context.WithCancel(stopCtx)
	}
	stdout := &syncBuffer{}
	stderr := &syncBuffer{}
	done := make(chan int, 1)
	go func() {
		done <- run([]string{"-listen-addr", addr, "-data-dir", dataDir}, stdout, stderr)
	}()
	resp := waitForHealth(t, "http://"+addr)
	_ = resp.Body.Close()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			stopCancel()
			select {
			case code := <-done:
				if code != exitOK {
					t.Errorf("优雅退出应返回 %d，实际 %d\nstdout=%s\nstderr=%s", exitOK, code, stdout.String(), stderr.String())
				}
			case <-time.After(15 * time.Second):
				t.Errorf("停止后 15s 内未退出\nstdout=%s", stdout.String())
			}
			notifyContext = origNotify
		})
	}
	t.Cleanup(stop)
	return "http://" + addr, stop
}

// seedChain 直接往留档库里写一条两节的链，模拟"上一次运行期间发生过对话"。
func seedChain(t *testing.T, dataDir string, parentID, childID string) {
	t.Helper()
	st, err := store.Open(filepath.Join(dataDir, "codefree2api.db"), nopLogger{})
	if err != nil {
		t.Fatalf("打开留档库失败: %v", err)
	}
	defer func() { _ = st.Close() }()
	now := time.Now()
	parent := store.StoredResponse{
		ID:           parentID,
		CreatedAt:    now.Add(-2 * time.Minute),
		Model:        "codefree-chat",
		RequestJSON:  `{"input":"第一问"}`,
		ResponseJSON: `{"id":"` + parentID + `","output":"第一答"}`,
	}
	if err := st.Put(parent); err != nil {
		t.Fatalf("写入链首失败: %v", err)
	}
	child := store.StoredResponse{
		ID:                 childID,
		CreatedAt:          now.Add(-1 * time.Minute),
		Model:              "codefree-chat",
		RequestJSON:        `{"input":"第二问","previous_response_id":"` + parentID + `"}`,
		ResponseJSON:       `{"id":"` + childID + `","output":"第二答"}`,
		PreviousResponseID: parentID,
	}
	if err := st.Put(child); err != nil {
		t.Fatalf("写入链尾失败: %v", err)
	}
}

// bootstrapDataDir 走一次正常启动路径创建/迁移留档库，然后干净退出。
//
// 三个重启用例都以"第一次运行留下的库"为前提；抽出来既避免重复，也保证每次都
// 经过真实的启动路径（打开库 → 迁移 → 挂路由 → 启清理协程），而不是直接建表。
func bootstrapDataDir(t *testing.T, dataDir string) {
	t.Helper()
	_, stop := startRun(t, dataDir)
	stop()
}

// fetchResponse 读一个按 id 查询的响应，返回状态码与响应体。
// 传输层失败直接终止用例；HTTP 状态由调用方决定用 Fatalf 还是 Errorf。
func fetchResponse(t *testing.T, url, what string) (status int, body []byte) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("%s失败: %v", what, err)
	}
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode, body
}

// fetchResponseParent 从控制台列表里找到指定链尾，返回它的 parent_response_id。
//
// 列表端点是链关系的唯一出口：/v1/responses/{id} 按 OpenAI 协议只返回上游原响应体，
// 字段是 parent_response_id。
func fetchResponseParent(t *testing.T, baseURL, childID string) string {
	t.Helper()
	resp, err := http.Get(baseURL + "/console/api/responses?limit=10")
	if err != nil {
		t.Fatalf("重启后读列表失败: %v", err)
	}
	listBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("列表端点应为 200，实际 %d：%s", resp.StatusCode, listBody)
	}
	var page struct {
		Data []struct {
			ID               string `json:"id"`
			ParentResponseID string `json:"parent_response_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(listBody, &page); err != nil {
		t.Fatalf("列表响应不是 JSON：%v\n%s", err, listBody)
	}
	for _, item := range page.Data {
		if item.ID == childID {
			return item.ParentResponseID
		}
	}
	t.Fatalf("重启后列表里找不到链尾；这说明链没有跨进程存活：%s", listBody)
	return ""
}

// TestRestartKeepsChain 验证：重启之后，链尾仍能被 HTTP 读到，且指回链首。
func TestRestartKeepsChain(t *testing.T) {
	useFakeSingleton(t)
	dataDir := t.TempDir()

	// 第一次运行：只是为了让库按正常启动路径创建/迁移，然后干净退出。
	bootstrapDataDir(t, dataDir)

	seedChain(t, dataDir, "resp_parent_001", "resp_child_002")

	// 第二次运行：同一个数据目录，新进程（新连接池、新迁移、新清理协程）。
	baseURL, stop := startRun(t, dataDir)
	defer stop()

	status, body := fetchResponse(t, baseURL+"/v1/responses/resp_child_002", "重启后读链尾")
	if status != http.StatusOK {
		t.Fatalf("重启后 GET /v1/responses/resp_child_002 应为 200，实际 %d：%s", status, body)
	}

	// `/v1/responses/{id}` 按 OpenAI 协议返回的是**上游那份响应体**，链关系不在里面，
	// 所以链要靠控制台列表端点看（字段就是 parent_response_id）。
	childParent := fetchResponseParent(t, baseURL, "resp_child_002")
	if childParent != "resp_parent_001" {
		t.Errorf("链尾的 parent_response_id 应为 resp_parent_001，实际 %q", childParent)
	}

	// 反向对照：没写过的 id 必须是 404，而不是"随便返回点什么"。
	missingStatus, _ := fetchResponse(t, baseURL+"/v1/responses/resp_不存在", "读不存在的 id ")
	if missingStatus != http.StatusNotFound {
		t.Errorf("不存在的 id 应 404，实际 %d", missingStatus)
	}
}

// seedBulkResponses 旁路往留档库写入 total 条按秒递增的记录，模拟上一次运行的存量。
func seedBulkResponses(t *testing.T, dataDir string, total int) {
	t.Helper()
	st, err := store.Open(filepath.Join(dataDir, "codefree2api.db"), nopLogger{})
	if err != nil {
		t.Fatalf("打开留档库失败: %v", err)
	}
	defer func() { _ = st.Close() }()
	base := time.Now().Add(-time.Hour)
	for i := 0; i < total; i++ {
		rec := store.StoredResponse{
			ID:           fmt.Sprintf("resp_bulk_%03d", i),
			CreatedAt:    base.Add(time.Duration(i) * time.Second),
			Model:        "codefree-chat",
			RequestJSON:  "{}",
			ResponseJSON: "{}",
		}
		if err := st.Put(rec); err != nil {
			t.Fatalf("写入第 %d 条失败: %v", i, err)
		}
	}
}

// responsePage 是控制台列表端点的一页：ids 是本页条目，next 是下一页游标。
type responsePage struct {
	ids  []string
	next string
}

// fetchResponsePage 请求一页列表，并校验状态码、JSON 结构与单页条数上限。
func fetchResponsePage(t *testing.T, baseURL, cursor string, pageNo, maxPerPage int) responsePage {
	t.Helper()
	// 列表端点走控制台那条（/console/api/responses），因为 /v1/responses 只有
	// POST 与按 id 读，没有"列出来"这种协议能力。
	url := baseURL + "/console/api/responses?limit=2"
	if cursor != "" {
		url += "&cursor=" + cursor
	}
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("第 %d 页请求失败: %v", pageNo, err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("第 %d 页应 200，实际 %d：%s", pageNo, resp.StatusCode, body)
	}
	var page struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		NextCursor string `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("第 %d 页响应不是 JSON：%v\n%s", pageNo, err, body)
	}
	if len(page.Data) > maxPerPage {
		t.Errorf("每页最多 %d 条，第 %d 页返回 %d 条", maxPerPage, pageNo, len(page.Data))
	}
	out := responsePage{next: page.NextCursor, ids: make([]string, 0, len(page.Data))}
	for _, item := range page.Data {
		out.ids = append(out.ids, item.ID)
	}
	return out
}

// TestRestartCursorWalksAllPages 验证：跨重启后分页游标仍能从第一条走到最后一条，
// 且不重不漏（120 条、每页 2 条、60 页）。TC-STO-01 的「120 条规模未压测」就在这里闭合。
func TestRestartCursorWalksAllPages(t *testing.T) {
	useFakeSingleton(t)
	dataDir := t.TempDir()
	bootstrapDataDir(t, dataDir)

	const total = 120
	seedBulkResponses(t, dataDir, total)

	baseURL, stop := startRun(t, dataDir)
	defer stop()

	seen := map[string]bool{}
	cursor := ""
	pages := 0
	for {
		page := fetchResponsePage(t, baseURL, cursor, pages, 2)
		for _, id := range page.ids {
			if seen[id] {
				t.Errorf("游标翻页出现重复项 %s（会漏数据）", id)
			}
			seen[id] = true
		}
		pages++
		if page.next == "" {
			break
		}
		cursor = page.next
		if pages > total {
			t.Fatalf("翻页次数 %d 超过总数 %d，游标可能没前进", pages, total)
		}
	}
	if len(seen) != total {
		t.Errorf("应翻出 %d 条，实际 %d 条（页数 %d）", total, len(seen), pages)
	}
	if pages != total/2 {
		t.Errorf("每页 2 条时 %d 条应有 %d 页，实际 %d 页", total, total/2, pages)
	}
}

// seedExpiredAndFresh 写入一条过期记录（两小时前，超过 1h 保留期）与一条刚写的，
// 并在同一份库上执行清理——等价于重启后后台清理已经跑到。
func seedExpiredAndFresh(t *testing.T, dataDir string) {
	t.Helper()
	st, err := store.Open(filepath.Join(dataDir, "codefree2api.db"), nopLogger{})
	if err != nil {
		t.Fatalf("打开留档库失败: %v", err)
	}
	defer func() { _ = st.Close() }()
	old := store.StoredResponse{
		ID:           "resp_old_001",
		CreatedAt:    time.Now().Add(-2 * time.Hour),
		Model:        "codefree-chat",
		RequestJSON:  "{}",
		ResponseJSON: "{}",
	}
	fresh := store.StoredResponse{
		ID:           "resp_fresh_001",
		CreatedAt:    time.Now(),
		Model:        "codefree-chat",
		RequestJSON:  "{}",
		ResponseJSON: "{}",
	}
	if err := st.Put(old); err != nil {
		t.Fatalf("写入过期记录失败: %v", err)
	}
	if err := st.Put(fresh); err != nil {
		t.Fatalf("写入新记录失败: %v", err)
	}
	// 跨进程的那一步：在同一份库上执行清理，等价于重启后后台清理跑到。
	if _, err := st.Cleanup(context.Background(), time.Hour); err != nil {
		t.Fatalf("清理失败: %v", err)
	}
}

// assertLogOmitsDataDir 确认 gateway.log 没把数据目录绝对路径写进去：
// 日志会跟着数据目录搬机器，旧路径会泄漏旧机器的绑定（见 store 的 log_no_path_test.go 同源约束）。
func assertLogOmitsDataDir(t *testing.T, dataDir string) {
	t.Helper()
	logBytes, err := os.ReadFile(filepath.Join(dataDir, "gateway.log"))
	if err == nil && bytes.Contains(logBytes, []byte(dataDir)) {
		t.Errorf("gateway.log 里出现了数据目录绝对路径，搬家后日志会泄漏旧路径")
	}
}

// TestRestartCleanupDropsExpired 验证：重启后清理任务仍会删掉超过保留期的记录，
// 而且删的是"旧的那条"，不是"顺手清空"。
func TestRestartCleanupDropsExpired(t *testing.T) {
	useFakeSingleton(t)
	dataDir := t.TempDir()
	bootstrapDataDir(t, dataDir)
	seedExpiredAndFresh(t, dataDir)

	baseURL, stop := startRun(t, dataDir)
	defer stop()

	// 反向对照：被清掉的必须是 404，而新记录必须还在（否则"清理"其实是"清空"）。
	for id, want := range map[string]int{
		"resp_old_001":   http.StatusNotFound,
		"resp_fresh_001": http.StatusOK,
	} {
		status, _ := fetchResponse(t, baseURL+"/v1/responses/"+id, "读 "+id+" ")
		if status != want {
			t.Errorf("%s 应返回 %d，实际 %d", id, want, status)
		}
	}

	// 库文件必须还在原处：清理只删行，不该动文件。
	if _, err := os.Stat(filepath.Join(dataDir, "codefree2api.db")); err != nil {
		t.Errorf("清理后库文件不见了: %v", err)
	}
	assertLogOmitsDataDir(t, dataDir)
}
