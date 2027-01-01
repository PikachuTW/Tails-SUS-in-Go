package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/bwmarrin/discordgo"
)

const maxAttachmentBytes = 10 << 20

var errAttachmentsTooLarge = errors.New("attachments too large")

func downloadAttachments(bot *discordgo.Session, attachments []*discordgo.MessageAttachment) ([]*discordgo.File, error) {
	total := 0
	for _, attachment := range attachments {
		total += attachment.Size
	}
	if total > maxAttachmentBytes {
		return nil, errAttachmentsTooLarge
	}

	files := make([]*discordgo.File, 0, len(attachments))
	for _, attachment := range attachments {
		data, err := download(bot.Client, attachment.URL)
		if err != nil {
			return nil, err
		}
		files = append(files, &discordgo.File{
			Name:        attachment.Filename,
			ContentType: attachment.ContentType,
			Reader:      bytes.NewReader(data),
		})
	}
	return files, nil
}

func download(client *http.Client, url string) ([]byte, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAttachmentBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxAttachmentBytes {
		return nil, errAttachmentsTooLarge
	}
	return data, nil
}

func rewindFiles(files []*discordgo.File) error {
	for _, file := range files {
		if seeker, ok := file.Reader.(io.Seeker); ok {
			if _, err := seeker.Seek(0, io.SeekStart); err != nil {
				return err
			}
		}
	}
	return nil
}

func downloadErrorReply(err error) string {
	if errors.Is(err, errAttachmentsTooLarge) {
		return "附件太大了，總共最多 " + strconv.Itoa(maxAttachmentBytes>>20) + " MB"
	}
	return "附件下載失敗，請再試一次"
}
