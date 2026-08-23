package main

import (
	"log"
	"time"

	"github.com/rubiojr/go-pirateaudio/textview"
)

func main() {
	opts := textview.DefaultOpts
	opts.FGColor = textview.GREEN
	tv, err := textview.OpenWithOptions(opts)
	if err != nil {
		log.Fatal(err)
	}
	defer tv.Close()
	if err := tv.Draw(""); err != nil {
		log.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	if err := tv.DrawChars("Wake up, Neo..."); err != nil {
		log.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	if err := tv.DrawChars("The Matrix has you..."); err != nil {
		log.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	if err := tv.DrawChars("Follow the white rabbit."); err != nil {
		log.Fatal(err)
	}
}
