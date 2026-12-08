package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"strings"
)

const (
	graphBacklog       = 10_000
	graphChats         = 100
	graphMinBodyBytes  = 1_000
	graphMaxBodyBytes  = 60_000
	graphPartBytes     = 23 << 10 // Leave room for the Teams part header and marker.
	graphReadRate      = 8
	graphWriteRate     = 4
	graphChatWriteRate = 1
	graphFaultInterval = 500
	graphRetrySeconds  = 10
	millisPerSecond    = 1_000
	graphMaxAttempts   = graphBacklog * (2 + (graphMaxBodyBytes+graphPartBytes-1)/graphPartBytes)
)

type graphItem struct {
	ID      string        `json:"id"`
	ChatID  string        `json:"chatId"`
	Body    string        `json:"body"`
	Parts   []string      `json:"parts"`
	Card    *graphCard    `json:"card,omitempty"`
	Mention *graphMention `json:"mention,omitempty"`
}

type graphCard struct {
	Type    string          `json:"type"`
	Version string          `json:"version"`
	Body    []graphCardText `json:"body"`
}

type graphCardText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type graphMention struct {
	UserID      string `json:"userId"`
	DisplayName string `json:"displayName"`
}

type graphFault struct {
	Attempt           int    `json:"attempt"`
	AtMillis          int64  `json:"atMillis"`
	ChatID            string `json:"chatId"`
	Status            int    `json:"status"`
	Scope             string `json:"scope"`
	RetryAfterSeconds int    `json:"retryAfterSeconds"`
}

type graphPlan struct {
	AccountReadsPerSecond  int          `json:"accountReadsPerSecond"`
	AccountWritesPerSecond int          `json:"accountWritesPerSecond"`
	ChatWritesPerSecond    int          `json:"chatWritesPerSecond"`
	WriteRequests          int          `json:"writeRequests"`
	WriteAttempts          int          `json:"writeAttempts"`
	TheoreticalMillis      int64        `json:"theoreticalMillis"`
	DrainBudgetMillis      int64        `json:"drainBudgetMillis"`
	Faults                 []graphFault `json:"faults"`
}

func generateGraph(root string, rng *rand.Rand, items int) error {
	var pending [graphChats]int
	err := writeNew(filepath.Join(root, "backlog.jsonl"), func(w *bufio.Writer) error {
		enc := json.NewEncoder(w)
		for i := range items {
			item := graphInput(rng, i)
			pending[i%graphChats] += len(item.Parts) + 1
			if err := enc.Encode(item); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	schedule, err := graphSchedule(pending)
	if err != nil {
		return err
	}
	return writeNew(filepath.Join(root, "schedule.json"), func(w *bufio.Writer) error {
		return json.NewEncoder(w).Encode(schedule)
	})
}

func graphChatID(i int) string {
	return fmt.Sprintf("graph-%02d", i)
}

func graphInput(rng *rand.Rand, i int) graphItem {
	size := graphMinBodyBytes + rng.IntN(graphMaxBodyBytes-graphMinBodyBytes+1)
	paragraph := fmt.Sprintf("Fixture answer %05d %016x. Seeded text for backlog delivery.\n\n", i+1, rng.Uint64())
	body := strings.Repeat(paragraph, (size+len(paragraph)-1)/len(paragraph))[:size]
	item := graphItem{
		ID: fmt.Sprintf("answer-%05d", i+1), ChatID: graphChatID(i % graphChats), Body: body,
		Parts: make([]string, 0, (size+graphPartBytes-1)/graphPartBytes),
	}
	for start := 0; start < size; start += graphPartBytes {
		item.Parts = append(item.Parts, body[start:min(size, start+graphPartBytes)])
	}
	if (i+i/graphChats)%2 == 0 {
		item.Card = &graphCard{"AdaptiveCard", "1.4", []graphCardText{{"TextBlock", item.ID}}}
	} else {
		item.Mention = &graphMention{"fixture-owner", "Fixture Owner"}
	}
	return item
}

func graphSchedule(pending [graphChats]int) (graphPlan, error) {
	plan := graphPlan{
		AccountReadsPerSecond: graphReadRate, AccountWritesPerSecond: graphWriteRate,
		ChatWritesPerSecond: graphChatWriteRate, Faults: make([]graphFault, 0),
	}
	for _, n := range pending {
		plan.WriteRequests += n
	}
	left, next := plan.WriteRequests, 0
	var ready [graphChats]int64
	const writeInterval = millisPerSecond / graphWriteRate
	nextWrite := int64(writeInterval)
	for attempt := 1; left > 0 && attempt <= graphMaxAttempts; attempt++ {
		chat := nextGraphChat(&pending, &ready, next, nextWrite)
		at := max(nextWrite, ready[chat])
		plan.TheoreticalMillis, plan.WriteAttempts = at, attempt
		next = (chat + 1) % graphChats
		nextWrite = at + writeInterval
		ready[chat] = at + millisPerSecond/graphChatWriteRate
		if attempt%graphFaultInterval == 0 {
			scope := [...]string{"chat", "account", "call"}[(attempt/graphFaultInterval-1)%3]
			plan.Faults = append(plan.Faults, graphFault{attempt, at, graphChatID(chat), 429, scope, graphRetrySeconds})
			ready[chat] = at + graphRetrySeconds*millisPerSecond
			if scope == "account" {
				nextWrite = ready[chat]
			}
			continue
		}
		pending[chat]--
		left--
	}
	if left != 0 {
		return graphPlan{}, fmt.Errorf("graph schedule still has %d writes after %d attempts", left, graphMaxAttempts)
	}
	plan.DrainBudgetMillis = plan.TheoreticalMillis * 6 / 5
	return plan, nil
}

func nextGraphChat(pending *[graphChats]int, ready *[graphChats]int64, next int, now int64) int {
	// Pick the first ready chat in round-robin order. When none are ready,
	// advance to the earliest chat head without changing its FIFO order.
	best := -1
	for i := range graphChats {
		chat := (next + i) % graphChats
		if pending[chat] == 0 {
			continue
		}
		if ready[chat] <= now {
			return chat
		}
		if best == -1 || ready[chat] < ready[best] {
			best = chat
		}
	}
	return best
}
