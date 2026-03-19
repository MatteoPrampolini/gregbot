package main

import (
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/joho/godotenv"
)

func main() {
	log.Println("starting GregBot")

	_ = godotenv.Load()

	appCfg := loadAppConfig()
	initRuntimeState()

	ptero := NewPterodactylClient(appCfg.Pterodactyl)

	bot, err := NewDiscordBot(appCfg, ptero)
	if err != nil {
		log.Fatal(err)
	}
	defer bot.Close()

	if err := bot.Open(); err != nil {
		log.Fatal(err)
	}

	log.Println("GregBot online")

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	log.Println("GregBot shutting down")
}
