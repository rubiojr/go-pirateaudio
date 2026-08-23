package main

import (
	"errors"
	"log"
	"time"

	"github.com/rubiojr/go-pirateaudio/textview"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() (err error) {
	opts := textview.DefaultOpts
	opts.FontSize = 20
	opts.FGColor = textview.GREEN
	tv, err := textview.OpenWithOptions(opts)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, tv.Close())
	}()
	if err := tv.Draw(""); err != nil {
		return err
	}
	time.Sleep(3 * time.Second)
	if err := tv.DrawChars("Wake up, Neo..."); err != nil {
		return err
	}
	time.Sleep(3 * time.Second)
	if err := tv.DrawChars("The Matrix has you..."); err != nil {
		return err
	}
	time.Sleep(3 * time.Second)
	if err := tv.DrawChars("Follow the white rabbit."); err != nil {
		return err
	}
	return nil
}
