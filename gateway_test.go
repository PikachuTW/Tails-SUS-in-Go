package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/gorilla/websocket"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type gatewayMessage struct {
	Op   int `json:"op"`
	Data struct {
		Status     string `json:"status"`
		Activities []struct {
			Name string `json:"name"`
		} `json:"activities"`
	} `json:"d"`
}

func startFakeGateway(t *testing.T) (url string, statusUpdates <-chan gatewayMessage) {
	t.Helper()
	updates := make(chan gatewayMessage, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		defer conn.Close()

		send := func(payload string) {
			if err := conn.WriteMessage(websocket.TextMessage, []byte(payload)); err != nil {
				t.Errorf("write to bot: %v", err)
			}
		}
		send(`{"op":10,"d":{"heartbeat_interval":40000}}`)
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var message gatewayMessage
			if json.Unmarshal(data, &message) != nil {
				continue
			}
			switch message.Op {
			case 2:
				send(`{"op":0,"s":1,"t":"READY","d":{"v":9,"session_id":"session","user":{"id":"99","username":"bot"},"guilds":[]}}`)
			case 3:
				updates <- message
			}
		}
	}))
	t.Cleanup(server.Close)
	return "ws" + strings.TrimPrefix(server.URL, "http"), updates
}

func TestStatusIsSetAfterConnecting(t *testing.T) {
	gatewayURL, statusUpdates := startFakeGateway(t)

	bot, err := discordgo.New("Bot test")
	if err != nil {
		t.Fatal(err)
	}
	bot.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return response(r, http.StatusOK, `{"url":"`+gatewayURL+`"}`), nil
	})}
	bot.AddHandler(OnReady)
	if err := bot.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bot.Close() })

	select {
	case update := <-statusUpdates:
		if update.Data.Status != "online" {
			t.Errorf("status = %q, want online", update.Data.Status)
		}
		if len(update.Data.Activities) != 1 || update.Data.Activities[0].Name != "s?help | Made By Tails" {
			t.Errorf("activities = %+v", update.Data.Activities)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("bot did not update its status")
	}
}
