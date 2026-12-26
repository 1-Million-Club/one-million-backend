package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"text/tabwriter"
	"time"

	"github.com/1-Million-Club/one-million-backend/internal/config"
	"github.com/1-Million-Club/one-million-backend/internal/database"
	"github.com/1-Million-Club/one-million-backend/internal/learn"
)

const learnUsage = `usage:
  onemc learn list
  onemc learn add --category "Investing basics" --title "..." --video <YouTube link> --duration 32m10s
                  [--presenter "..."] [--description "..."] [--year 2027] [--position 1]
  onemc learn edit [any of the flags above] <item-id>
  onemc learn publish <item-id>
  onemc learn hide <item-id>
  onemc learn attach --title "..." (--link https://... | --file notes.pdf) <item-id>
  onemc learn detach <material-id>

A new item is hidden until you publish it. Without --year, every active
member sees it; --year 0 on edit goes back to that`

// learnCommand manages the Learn catalogue.
func learnCommand(ctx context.Context, cfg *config.Config, args []string, out io.Writer) error {
	pool, err := database.Connect(ctx, cfg.DB)
	if err != nil {
		return err
	}
	defer pool.Close()
	store, err := openStore(cfg)
	if err != nil {
		return err
	}
	svc := learn.NewService(pool, store, nil)

	verb, rest := args[0], args[1:]
	switch verb {
	case "add", "edit":
		return learnSave(ctx, svc, verb, rest, out)
	case "attach":
		return learnAttach(ctx, svc, rest, out)
	case "list":
		return learnList(ctx, svc, out)
	}
	if len(rest) != 1 {
		return errors.New(learnUsage)
	}
	switch verb {
	case "publish":
		err = svc.Publish(ctx, rest[0], true)
	case "hide":
		err = svc.Publish(ctx, rest[0], false)
	case "detach":
		err = svc.Detach(ctx, rest[0])
	default:
		return errors.New(learnUsage)
	}
	if err == nil {
		fmt.Fprintln(out, "Done.")
	}
	return err
}

func learnSave(ctx context.Context, svc *learn.Service, verb string, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("learn "+verb, flag.ContinueOnError)
	category := fs.String("category", "", "the group it's listed under")
	title := fs.String("title", "", "the video's title")
	presenter := fs.String("presenter", "", "who presents it")
	description := fs.String("description", "", "a short description")
	video := fs.String("video", "", "a YouTube link or video id")
	duration := fs.Duration("duration", 0, "how long it is, for example 32m10s")
	year := fs.Int("year", 0, "only for this year's members; 0 for every active member")
	position := fs.Int("position", 0, "its place in the category")
	if err := fs.Parse(args); err != nil {
		return err
	}
	// Only flags that were given change anything.
	var c learn.Change
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "category":
			c.Category = category
		case "title":
			c.Title = title
		case "presenter":
			c.Presenter = presenter
		case "description":
			c.Description = description
		case "video":
			c.Video = video
		case "duration":
			c.Duration = duration
		case "year":
			c.Year = year
		case "position":
			c.Position = position
		}
	})
	if verb == "edit" {
		if fs.NArg() != 1 || fs.NFlag() == 0 {
			return errors.New(learnUsage)
		}
		if err := svc.Edit(ctx, fs.Arg(0), c); err != nil {
			return err
		}
		fmt.Fprintln(out, "Saved.")
		return nil
	}
	if fs.NArg() != 0 {
		return errors.New(learnUsage)
	}
	id, err := svc.Add(ctx, c)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Added %s, hidden. To show it: onemc learn publish %s\n", id, id)
	return nil
}

func learnAttach(ctx context.Context, svc *learn.Service, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("learn attach", flag.ContinueOnError)
	title := fs.String("title", "", "what members see")
	link := fs.String("link", "", "an https link")
	file := fs.String("file", "", "a PDF, JPEG or PNG to upload")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 || (*link == "") == (*file == "") {
		return errors.New(learnUsage)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	var id string
	var err error
	if *link != "" {
		id, err = svc.AttachLink(ctx, fs.Arg(0), *title, *link)
	} else {
		var data []byte
		if data, err = os.ReadFile(*file); err != nil {
			return fmt.Errorf("reading file: %w", err)
		}
		id, err = svc.AttachFile(ctx, fs.Arg(0), *title, data)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Attached %s.\n", id)
	return nil
}

func learnList(ctx context.Context, svc *learn.Service, out io.Writer) error {
	rows, err := svc.All(ctx)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tCATEGORY\tPLACE\tTITLE\tFOR\tSTATUS")
	for i := range rows {
		r := &rows[i]
		if r.Material != "" {
			fmt.Fprintf(tw, "%s\t\t\t  + %s (%s)\t\t\n", r.ID, r.Title, r.Material)
			continue
		}
		who, status := "everyone", "hidden"
		if r.Year != nil {
			who = fmt.Sprintf("%d", *r.Year)
		}
		if r.Published {
			status = "published"
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\t%s\n", r.ID, r.Category, r.Position, r.Title, who, status)
	}
	return tw.Flush()
}
