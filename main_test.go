package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bwmarrin/discordgo"
)

const (
	botID       = "99"
	guildID     = "guild"
	channelID   = "channel"
	threadID    = "thread"
	targetID    = "111111111111111111"
	otherID     = "222222222222222222"
	listWebhook = "GET /channels/channel/webhooks"
	newWebhook  = "POST /channels/channel/webhooks"
)

type execution struct {
	Thread  string
	Name    string
	Avatar  string
	Content string
	Files   []string
}

type reply struct {
	Channel string
	Body    string
}

type fakeDiscord struct {
	listStatus     int
	createStatus   int
	executeStatus  int
	downloadStatus int
	latency        time.Duration
	disconnectOn   string

	mu         sync.Mutex
	webhooks   []*discordgo.Webhook
	requests   []string
	executions []execution
	replies    []reply
}

func newFakeDiscord() *fakeDiscord {
	webhookEntries.Clear()
	threadParents.Clear()
	return &fakeDiscord{
		listStatus:     http.StatusOK,
		createStatus:   http.StatusOK,
		executeStatus:  http.StatusOK,
		downloadStatus: http.StatusOK,
		webhooks:       []*discordgo.Webhook{{ID: "existing", Token: "token", User: &discordgo.User{ID: botID}}},
	}
}

func response(r *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    r,
	}
}

func (f *fakeDiscord) RoundTrip(r *http.Request) (*http.Response, error) {
	time.Sleep(f.latency)
	if f.disconnectOn != "" && strings.Contains(r.URL.String(), f.disconnectOn) {
		return nil, io.ErrUnexpectedEOF
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	status, body := f.handle(r)
	return response(r, status, body), nil
}

func (f *fakeDiscord) handle(r *http.Request) (int, string) {
	if r.URL.Host == "cdn.test" {
		f.requests = append(f.requests, "DOWNLOAD "+r.URL.Path)
		return f.downloadStatus, "data of " + r.URL.Path
	}

	_, path, _ := strings.Cut(r.URL.Path, "/api/v"+discordgo.APIVersion)
	route := r.Method + " " + path
	f.requests = append(f.requests, route)

	failure := `{"message":"failed","code":1}`
	switch {
	case route == "GET /channels/"+channelID:
		return http.StatusOK, `{"id":"channel","type":0,"parent_id":"category"}`
	case route == "GET /channels/"+threadID:
		return http.StatusOK, `{"id":"thread","type":11,"parent_id":"channel"}`
	case route == listWebhook:
		if f.listStatus != http.StatusOK {
			return f.listStatus, failure
		}
		return http.StatusOK, mustJSON(f.webhooks)
	case route == newWebhook:
		if f.createStatus != http.StatusOK {
			return f.createStatus, failure
		}
		webhook := &discordgo.Webhook{ID: fmt.Sprintf("created%d", len(f.requests)), Token: "token", User: &discordgo.User{ID: botID}}
		f.webhooks = append(f.webhooks, webhook)
		return http.StatusOK, mustJSON(webhook)
	case strings.HasPrefix(route, "POST /webhooks/"):
		id := strings.Split(path, "/")[2]
		if !slices.ContainsFunc(f.webhooks, func(w *discordgo.Webhook) bool { return w.ID == id }) {
			return http.StatusNotFound, `{"message":"Unknown Webhook","code":10015}`
		}
		if f.executeStatus != http.StatusOK {
			return f.executeStatus, failure
		}
		f.executions = append(f.executions, readExecution(r))
		return http.StatusOK, `{"id":"sent"}`
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/messages"):
		body, _ := io.ReadAll(r.Body)
		f.replies = append(f.replies, reply{Channel: strings.Split(path, "/")[2], Body: string(body)})
		return http.StatusOK, `{"id":"reply"}`
	case r.Method == http.MethodDelete:
		return http.StatusNoContent, ""
	case route == "GET /users/"+targetID:
		return http.StatusOK, `{"id":"` + targetID + `","username":"username"}`
	case route == "GET /guilds/"+guildID+"/members/"+targetID:
		return http.StatusOK, `{"nick":"nickname","avatar":"guildavatar","user":{"id":"` + targetID + `","username":"username"}}`
	}
	return http.StatusNotFound, failure
}

func mustJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func readExecution(r *http.Request) execution {
	var payload io.Reader = r.Body
	var files []string
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		if err := r.ParseMultipartForm(maxAttachmentBytes); err != nil {
			panic(err)
		}
		payload = strings.NewReader(r.FormValue("payload_json"))
		for i := range len(r.MultipartForm.File) {
			file, header, err := r.FormFile(fmt.Sprintf("files[%d]", i))
			if err != nil {
				panic(err)
			}
			data, _ := io.ReadAll(file)
			files = append(files, header.Filename+": "+string(data))
		}
	}

	var params discordgo.WebhookParams
	if err := json.NewDecoder(payload).Decode(&params); err != nil {
		panic(err)
	}
	return execution{
		Thread:  r.URL.Query().Get("thread_id"),
		Name:    params.Username,
		Avatar:  params.AvatarURL,
		Content: params.Content,
		Files:   files,
	}
}

func (f *fakeDiscord) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	count := 0
	for _, request := range f.requests {
		if strings.HasPrefix(request, prefix) {
			count++
		}
	}
	return count
}

func newMessage(content string, attachmentSizes ...int) *discordgo.Message {
	message := &discordgo.Message{
		ID:        "message",
		ChannelID: channelID,
		GuildID:   guildID,
		Content:   content,
		Author:    &discordgo.User{ID: "author"},
	}
	for _, id := range []string{otherID, targetID} {
		if strings.Contains(content, id+">") {
			message.Mentions = append(message.Mentions, &discordgo.User{ID: id, Username: "username"})
		}
	}
	for i, size := range attachmentSizes {
		message.Attachments = append(message.Attachments, &discordgo.MessageAttachment{
			URL:         fmt.Sprintf("https://cdn.test/%d", i),
			Filename:    fmt.Sprintf("SPOILER_%d.png", i),
			ContentType: "image/png",
			Size:        size,
		})
	}
	return message
}

func (f *fakeDiscord) receive(message *discordgo.Message) {
	bot, err := discordgo.New("Bot test")
	if err != nil {
		panic(err)
	}
	bot.Client = &http.Client{Transport: f}
	bot.State.User = &discordgo.User{ID: botID}
	messageCreate(bot, &discordgo.MessageCreate{Message: message})
}

func TestSaySends(t *testing.T) {
	const avatar = "https://cdn.discordapp.com/guilds/guild/users/" + targetID + "/avatars/guildavatar.png"

	tests := []struct {
		name    string
		message *discordgo.Message
		thread  bool
		want    execution
	}{
		{
			name:    "plain name",
			message: newMessage("s?say 小明 你好"),
			want:    execution{Name: "小明", Content: "你好"},
		},
		{
			name:    "short alias and upper case",
			message: newMessage("S?S 小明 你好"),
			want:    execution{Name: "小明", Content: "你好"},
		},
		{
			name:    "plain name with a mention in the content",
			message: newMessage("s?say 小明 你好 <@" + targetID + ">"),
			want:    execution{Name: "小明", Content: "你好 <@" + targetID + ">"},
		},
		{
			name:    "short number is a plain name",
			message: newMessage("s?say 87 你好"),
			want:    execution{Name: "87", Content: "你好"},
		},
		{
			name:    "mention",
			message: newMessage("s?say <@" + targetID + "> 你好"),
			want:    execution{Name: "nickname", Avatar: avatar, Content: "你好"},
		},
		{
			name:    "legacy mention",
			message: newMessage("s?say <@!" + targetID + "> 你好"),
			want:    execution{Name: "nickname", Avatar: avatar, Content: "你好"},
		},
		{
			name:    "mention with another mention in the content",
			message: newMessage("s?say <@" + targetID + "> 你好 <@" + otherID + ">"),
			want:    execution{Name: "nickname", Avatar: avatar, Content: "你好 <@" + otherID + ">"},
		},
		{
			name:    "user ID",
			message: newMessage("s?say " + targetID + " 你好"),
			want:    execution{Name: "nickname", Avatar: avatar, Content: "你好"},
		},
		{
			name:    "multiple lines",
			message: newMessage("s?say 小明 第一行\n\n  第二行"),
			want:    execution{Name: "小明", Content: "第一行\n\n  第二行"},
		},
		{
			name:    "text and attachments",
			message: newMessage("s?say 小明 你好", 1, 1),
			want:    execution{Name: "小明", Content: "你好", Files: []string{"SPOILER_0.png: data of /0", "SPOILER_1.png: data of /1"}},
		},
		{
			name:    "attachment without text",
			message: newMessage("s?say 小明", maxAttachmentBytes),
			want:    execution{Name: "小明", Files: []string{"SPOILER_0.png: data of /0"}},
		},
		{
			name:    "thread",
			message: newMessage("s?say 小明 你好"),
			thread:  true,
			want:    execution{Thread: threadID, Name: "小明", Content: "你好"},
		},
		{
			name:    "attachment in a thread",
			message: newMessage("s?say 小明", 1),
			thread:  true,
			want:    execution{Thread: threadID, Name: "小明", Files: []string{"SPOILER_0.png: data of /0"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				discord := newFakeDiscord()
				if tt.thread {
					tt.message.ChannelID = threadID
				}
				discord.receive(tt.message)
				synctest.Wait()

				if want := []execution{tt.want}; !reflect.DeepEqual(discord.executions, want) {
					t.Errorf("executions = %+v, want %+v", discord.executions, want)
				}
				if len(discord.replies) != 0 {
					t.Errorf("unexpected replies: %+v", discord.replies)
				}
				if got := discord.count("DELETE"); got != 1 {
					t.Errorf("deletes = %d, want 1", got)
				}
			})
		})
	}
}

func TestSayReportsFailures(t *testing.T) {
	forbidden := func(f *fakeDiscord) { f.listStatus = http.StatusForbidden }

	tests := []struct {
		name        string
		message     *discordgo.Message
		setup       func(*fakeDiscord)
		wantReply   string
		wantDeletes int
	}{
		{
			name:        "cannot list webhooks",
			message:     newMessage("s?say 小明 你好"),
			setup:       forbidden,
			wantReply:   "管理 Webhook",
			wantDeletes: 1,
		},
		{
			name:    "cannot create webhook",
			message: newMessage("s?say 小明 你好"),
			setup: func(f *fakeDiscord) {
				f.webhooks = nil
				f.createStatus = http.StatusForbidden
			},
			wantReply:   "管理 Webhook",
			wantDeletes: 1,
		},
		{
			name:    "webhooks are full",
			message: newMessage("s?say 小明 你好"),
			setup: func(f *fakeDiscord) {
				f.webhooks = slices.Repeat([]*discordgo.Webhook{{ID: "other", User: &discordgo.User{ID: otherID}}}, 10)
			},
			wantReply:   "已經滿了",
			wantDeletes: 1,
		},
		{
			name:        "content rejected",
			message:     newMessage("s?say 小明 你好"),
			setup:       func(f *fakeDiscord) { f.executeStatus = http.StatusBadRequest },
			wantReply:   "超過2000字",
			wantDeletes: 1,
		},
		{
			name:        "sending text fails",
			message:     newMessage("s?say 小明 你好"),
			setup:       func(f *fakeDiscord) { f.executeStatus = http.StatusForbidden },
			wantReply:   "訊息傳送失敗，請再試一次",
			wantDeletes: 1,
		},
		{
			name:        "uploading attachment fails",
			message:     newMessage("s?say 小明", 1),
			setup:       func(f *fakeDiscord) { f.executeStatus = http.StatusRequestEntityTooLarge },
			wantReply:   "附件傳送失敗",
			wantDeletes: 1,
		},
		{
			name:      "attachments too large keep the message",
			message:   newMessage("s?say 小明", maxAttachmentBytes, 1),
			wantReply: "10 MB",
		},
		{
			name:      "failed download keeps the message",
			message:   newMessage("s?say 小明", 1),
			setup:     func(f *fakeDiscord) { f.downloadStatus = http.StatusNotFound },
			wantReply: "附件下載失敗",
		},
		{
			name:      "attachment without webhook permission keeps the message",
			message:   newMessage("s?say 小明", 1),
			setup:     forbidden,
			wantReply: "管理 Webhook",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				discord := newFakeDiscord()
				if tt.setup != nil {
					tt.setup(discord)
				}
				discord.receive(tt.message)
				synctest.Wait()

				if len(discord.executions) != 0 {
					t.Errorf("unexpected executions: %+v", discord.executions)
				}
				if len(discord.replies) != 1 || !strings.Contains(discord.replies[0].Body, tt.wantReply) {
					t.Errorf("replies = %+v, want one containing %q", discord.replies, tt.wantReply)
				}
				if got := discord.count("DELETE"); got != tt.wantDeletes {
					t.Errorf("deletes = %d, want %d", got, tt.wantDeletes)
				}
			})
		})
	}
}

func TestSayDoesNotLogURLs(t *testing.T) {
	for name, url := range map[string]string{
		"webhook token":  "/webhooks/existing/token",
		"attachment URL": "https://cdn.test/0",
	} {
		t.Run(name, func(t *testing.T) {
			var logs strings.Builder
			log.SetOutput(&logs)
			defer log.SetOutput(os.Stderr)

			discord := newFakeDiscord()
			discord.disconnectOn = url
			discord.receive(newMessage("s?say 小明", 1))

			if !strings.Contains(logs.String(), io.ErrUnexpectedEOF.Error()) {
				t.Errorf("logs do not contain the cause: %s", logs.String())
			}
			if strings.Contains(logs.String(), url) {
				t.Errorf("logs contain %q: %s", url, logs.String())
			}
			if len(discord.replies) != 1 {
				t.Errorf("replies = %+v, want 1", discord.replies)
			}
		})
	}
}

func TestSayDeletesAfterDownloading(t *testing.T) {
	discord := newFakeDiscord()
	discord.receive(newMessage("s?say 小明", 1))

	var steps []string
	for _, request := range discord.requests {
		method, path, _ := strings.Cut(request, " ")
		if method == "DOWNLOAD" || method == "DELETE" || strings.HasPrefix(path, "/webhooks/") {
			steps = append(steps, method)
		}
	}
	if want := []string{"DOWNLOAD", "DELETE", "POST"}; !slices.Equal(steps, want) {
		t.Errorf("steps = %v, want %v", steps, want)
	}
}

func TestSaySkipsUserLookupForPlainNames(t *testing.T) {
	discord := newFakeDiscord()
	discord.receive(newMessage("s?say 小明 你好"))

	if got := discord.count("GET /users/"); got != 0 {
		t.Errorf("user lookups = %d, want 0", got)
	}
}

func TestSayIgnoresWebhookWithoutUser(t *testing.T) {
	discord := newFakeDiscord()
	discord.webhooks = []*discordgo.Webhook{{ID: "unknown"}}
	discord.receive(newMessage("s?say 小明 你好"))

	if got := discord.count(newWebhook); got != 1 || len(discord.executions) != 1 {
		t.Errorf("created = %d, executions = %d, want 1 and 1", got, len(discord.executions))
	}
}

func TestWebhookIsCachedAcrossThreads(t *testing.T) {
	discord := newFakeDiscord()
	for range 3 {
		discord.receive(newMessage("s?say 小明 你好"))
		message := newMessage("s?say 小明 你好")
		message.ChannelID = threadID
		discord.receive(message)
	}

	if got := discord.count(listWebhook); got != 1 || len(discord.executions) != 6 {
		t.Errorf("lists = %d, executions = %d, want 1 and 6", got, len(discord.executions))
	}
}

func TestDeletedWebhookIsRecreated(t *testing.T) {
	discord := newFakeDiscord()
	discord.receive(newMessage("s?say 小明 你好"))
	discord.webhooks = nil
	discord.receive(newMessage("s?say 小明", 1))

	want := execution{Name: "小明", Files: []string{"SPOILER_0.png: data of /0"}}
	if len(discord.executions) != 2 || !reflect.DeepEqual(discord.executions[1], want) {
		t.Errorf("executions = %+v, want the second to be %+v", discord.executions, want)
	}
}

func TestWebhooksUpdateClearsGuildCache(t *testing.T) {
	discord := newFakeDiscord()
	sayAfterUpdate := func(updatedGuildID string) int {
		webhooksUpdate(nil, &discordgo.WebhooksUpdate{GuildID: updatedGuildID})
		discord.receive(newMessage("s?say 小明 你好"))
		return discord.count(listWebhook)
	}

	discord.receive(newMessage("s?say 小明 你好"))
	if got := sayAfterUpdate("another guild"); got != 1 {
		t.Errorf("lists after another guild's update = %d, want 1", got)
	}
	if got := sayAfterUpdate(guildID); got != 2 {
		t.Errorf("lists after this guild's update = %d, want 2", got)
	}
}

func TestConcurrentSayCreatesOneWebhook(t *testing.T) {
	const messages = 30
	discord := newFakeDiscord()
	discord.webhooks = nil
	discord.latency = time.Millisecond

	var wg sync.WaitGroup
	for range messages {
		wg.Go(func() { discord.receive(newMessage("s?say 小明 你好")) })
	}
	wg.Wait()

	if got := discord.count(newWebhook); got != 1 {
		t.Errorf("created webhooks = %d, want 1", got)
	}
	if got := discord.count("POST /webhooks/"); got != messages {
		t.Errorf("executions = %d, want %d", got, messages)
	}
}

func TestCommandReplies(t *testing.T) {
	tests := []struct {
		content string
		want    []string
	}{
		{"s?ping", []string{"機器人延遲"}},
		{"s?help", []string{"幫助頁面", "s?say", "s?invite", "s?ping"}},
		{"S?HELP", []string{"幫助頁面"}},
		{"s?invite", []string{"client_id=" + botID, fmt.Sprintf("permissions=%d", int64(invitePermissions)), supportServerURL}},
	}
	for _, tt := range tests {
		t.Run(tt.content, func(t *testing.T) {
			discord := newFakeDiscord()
			discord.receive(newMessage(tt.content))

			if len(discord.replies) != 1 {
				t.Fatalf("replies = %+v, want 1", discord.replies)
			}
			for _, want := range tt.want {
				if !strings.Contains(discord.replies[0].Body, want) {
					t.Errorf("reply %s does not contain %q", discord.replies[0].Body, want)
				}
			}
		})
	}
}

func TestIgnoredMessages(t *testing.T) {
	fromBot := newMessage("s?say 小明 你好")
	fromBot.Author.Bot = true
	fromWebhook := newMessage("s?say 小明 你好")
	fromWebhook.WebhookID = "webhook"

	for name, message := range map[string]*discordgo.Message{
		"bot":       fromBot,
		"webhook":   fromWebhook,
		"no prefix": newMessage("你好"),
		"empty":     newMessage("", 1),
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				discord := newFakeDiscord()
				discord.receive(message)
				synctest.Wait()

				if len(discord.requests) != 0 {
					t.Errorf("unexpected requests: %v", discord.requests)
				}
			})
		})
	}
}

func TestSkipFields(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"single line", "s?say 小明 你好", "你好"},
		{"blank lines", "s?say 小明 a\nb\n\nc", "a\nb\n\nc"},
		{"newline after target", "s?say 小明\na\n  b  c", "a\n  b  c"},
		{"code block", "s?say\n小明\n```go\n\tx\n```", "```go\n\tx\n```"},
		{"full-width space", "s?say 小明 你好　世界", "你好　世界"},
		{"extra spaces before content", "s?say  小明   你好", "你好"},
		{"no content", "s?say 小明", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := skipFields(tt.input, 2); got != tt.want {
				t.Errorf("skipFields(%q, 2) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}
