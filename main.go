package main

import (
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/bwmarrin/discordgo"
	"github.com/joho/godotenv"
)

func main() {
	if env := os.Getenv("ENV"); env != "production" {
		if err := godotenv.Load(); err != nil {
			log.Fatalf("Error loading .env file: %v", err)
		}
	}
	var token = os.Getenv("DISCORD_TOKEN")
	if token == "" {
		log.Fatal("DISCORD_TOKEN is not in env")
	}

	discord, err := discordgo.New("Bot " + token)
	if err != nil {
		log.Fatalf("error create discord client: %v", err)
	}

	discord.Identify.Intents = discordgo.IntentsGuildMessages | discordgo.IntentsGuildWebhooks

	discord.AddHandler(messageCreate)
	discord.AddHandler(OnReady)
	discord.AddHandler(webhooksUpdate)

	if err := discord.Open(); err != nil {
		log.Fatalf("error opening socket connection: %v", err)
	}

	log.Println("bot running")

	sc := make(chan os.Signal, 1)
	signal.Notify(sc, syscall.SIGINT, syscall.SIGTERM, os.Interrupt)
	<-sc

	err = discord.Close()
	if err != nil {
		log.Fatalf("error closing discord: %v", err)
	}
}

func OnReady(bot *discordgo.Session, ready *discordgo.Ready) {
	println("[READY] ", bot.State.User.Username)
	webhookEntries.Clear()

	if err := bot.UpdateGameStatus(0, "s?help | Made By Tails"); err != nil {
		log.Printf("Error updating status: %v", err)
	}
}
