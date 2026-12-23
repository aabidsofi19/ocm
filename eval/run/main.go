// Command run analyzes a batch of repositories and prints the results as JSON.
//
// It calls the same pipeline as cmd/ocm but without the server or database, and
// with a pinned clock so that Change Volatility is reproducible. Jobs are read
// from stdin as a JSON array.
package main

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"os"
	"time"

	"ocm/internal/model"
	"ocm/internal/pipeline"
)

type job struct {
	Name     string    `json:"name"`
	Path     string    `json:"path"`
	Strategy string    `json:"strategy"`
	CVDays   int       `json:"cvDays"`
	Now      time.Time `json:"now"`
}

type result struct {
	Name     string                        `json:"name"`
	Seconds  float64                       `json:"seconds"`
	Services []model.AnalysisServiceResult `json:"services"`
	Warnings []string                      `json:"warnings"`
}

func main() {
	var jobs []job
	if err := json.NewDecoder(os.Stdin).Decode(&jobs); err != nil {
		log.Fatal(err)
	}
	out := make([]result, 0, len(jobs))
	for _, j := range jobs {
		start := time.Now()
		res, err := pipeline.New(pipeline.Options{
			RepoPath:           j.Path,
			ServiceKeyStrategy: j.Strategy,
			CVWindow:           time.Duration(j.CVDays) * 24 * time.Hour,
			Now:                func() time.Time { return j.Now },
			Logger:             log.New(io.Discard, "", 0),
		}).Run(context.Background())
		if err != nil {
			log.Fatalf("%s: %v", j.Name, err)
		}
		out = append(out, result{j.Name, time.Since(start).Seconds(), res.Services, res.Warnings})
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		log.Fatal(err)
	}
}
