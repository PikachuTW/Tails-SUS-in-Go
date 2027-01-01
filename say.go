package main

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/bwmarrin/discordgo"
)

var (
	userMention = regexp.MustCompile(`^<@!?(\d+)>$`)
	userID      = regexp.MustCompile(`^\d{17,20}$`)
)

func handleSay(bot *discordgo.Session, message *discordgo.MessageCreate, args []string) {
	hasAttachments := len(message.Attachments) > 0
	if !hasAttachments {
		go deleteMessage(bot, message)
	}
	if len(args) < 2 || (len(args) == 2 && !hasAttachments) {
		return
	}

	name, avatarURL := resolveIdentity(bot, message, args[1])

	destination := resolveDestination(bot, message.GuildID, message.ChannelID)
	webhook, err := getWebhook(bot, destination)
	if err != nil {
		log.Printf("Error getting webhook: %v", err)
		sendMessage(bot, message.ChannelID, webhookErrorReply(err))
		return
	}

	var files []*discordgo.File
	if hasAttachments {
		files, err = downloadAttachments(bot, message.Attachments)
		if err != nil {
			log.Printf("Error downloading attachments: %v", redactURL(err))
			sendMessage(bot, message.ChannelID, downloadErrorReply(err))
			return
		}
		deleteMessage(bot, message)
	}

	err = executeWebhook(bot, destination, webhook, &discordgo.WebhookParams{
		Content:   skipFields(message.Content, 2),
		Username:  name,
		AvatarURL: avatarURL,
		Files:     files,
		AllowedMentions: &discordgo.MessageAllowedMentions{
			Parse: []discordgo.AllowedMentionType{discordgo.AllowedMentionTypeUsers},
		},
	})
	if err != nil {
		log.Printf("Error sending webhook: %v", redactURL(err))
		sendMessage(bot, message.ChannelID, sendErrorReply(err, hasAttachments))
	}
}

func resolveIdentity(bot *discordgo.Session, message *discordgo.MessageCreate, target string) (name string, avatarURL string) {
	user := findUser(bot, message.Mentions, target)
	if user == nil {
		return target, ""
	}

	if message.GuildID != "" {
		member, err := bot.GuildMember(message.GuildID, user.ID)
		if err == nil {
			return member.DisplayName(), member.AvatarURL("")
		}
		log.Printf("Error getting guild member, ignoring guild nickname and avatar: %v", err)
	}
	return user.DisplayName(), user.AvatarURL("")
}

func findUser(bot *discordgo.Session, mentions []*discordgo.User, target string) *discordgo.User {
	var targetID string
	if match := userMention.FindStringSubmatch(target); match != nil {
		targetID = match[1]
	} else if userID.MatchString(target) {
		targetID = target
	} else {
		return nil
	}

	for _, user := range mentions {
		if user.ID == targetID {
			return user
		}
	}

	user, err := bot.User(targetID)
	if err != nil {
		log.Printf("Error getting target user: %v", err)
		return nil
	}
	return user
}

func sendErrorReply(err error, hasAttachments bool) string {
	var restErr *discordgo.RESTError
	if errors.As(err, &restErr) && restErr.Response != nil && restErr.Response.StatusCode == http.StatusBadRequest {
		return "訊息傳送失敗，可能是內容超過2000字，或名稱含有Discord不允許的字"
	}
	if hasAttachments {
		return "附件傳送失敗，請重新傳一次"
	}
	return "訊息傳送失敗，請再試一次"
}

func redactURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Errorf("%s request failed: %w", urlErr.Op, urlErr.Err)
	}
	return err
}

func skipFields(s string, n int) string {
	s = strings.TrimSpace(s)
	for i := 0; i < n; i++ {
		end := strings.IndexFunc(s, unicode.IsSpace)
		if end == -1 {
			return ""
		}
		s = strings.TrimLeftFunc(s[end:], unicode.IsSpace)
	}
	return s
}
