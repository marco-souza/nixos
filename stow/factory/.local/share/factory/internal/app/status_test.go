package app

import (
	"strings"
	"testing"
	"time"

	"github.com/marco-souza/nixos/stow/factory/internal/job"
)

func TestStatusShowsSizeAndRex(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	repo := t.TempDir()
	now := time.Now()
	save := func(id string, mod func(*job.Job)) {
		j := job.New(job.NewArgs{ID: id, Branch: "feature/" + id, Base: "main", Feature: "f", Repo: repo, Slot: 1, Now: now})
		mod(&j)
		if err := job.Save(job.NewPaths(repo, id).JobFile, &j, now); err != nil {
			t.Fatal(err)
		}
	}
	save("tiny", func(j *job.Job) { j.Size, j.Spawner = job.SizeSmall, "rex" })
	save("big", func(*job.Job) {})

	out, err := Status(repo, "tiny", false, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"small", "rex factory-tiny"} {
		if !strings.Contains(out, want) {
			t.Errorf("tiny detail lacks %q:\n%s", want, out)
		}
	}
	out, err = Status(repo, "big", false, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"small", "rex "} {
		if strings.Contains(out, bad) {
			t.Errorf("big detail has %q:\n%s", bad, out)
		}
	}
	table, err := Status(repo, "", false, now)
	if err != nil {
		t.Fatal(err)
	}
	var tinyRow, bigRow string
	for l := range strings.Lines(table) {
		switch {
		case !strings.Contains(l, "requirements"):
		case strings.Contains(l, "tiny"):
			tinyRow = l
		case strings.Contains(l, "big"):
			bigRow = l
		}
	}
	if !strings.Contains(tinyRow, "small") || strings.Contains(bigRow, "small") {
		t.Errorf("table rows:\n%s", table)
	}
}
