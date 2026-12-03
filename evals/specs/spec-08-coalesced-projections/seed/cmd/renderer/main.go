package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
)

type chatResponse struct {
	MessageID string `json:"message_id"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	dbURL := os.Getenv("DATABASE_URL")
	natsURL := os.Getenv("NATS_URL")
	chatURL := os.Getenv("CHAT_API_URL")

	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		log.Fatalf("connect postgres: %v", err)
	}
	defer pool.Close()

	nc, err := nats.Connect(natsURL)
	if err != nil {
		log.Fatalf("connect nats: %v", err)
	}
	defer nc.Close()

	client := &http.Client{Timeout: 5 * time.Second}
	sub, err := nc.Subscribe("cards.update", func(msg *nats.Msg) {
		var card map[string]any
		if err := json.Unmarshal(msg.Data, &card); err != nil {
			return
		}
		if err := renderOnce(ctx, pool, client, chatURL, card); err != nil {
			log.Printf("render card %v: %v", card["id"], err)
		}
	})
	if err != nil {
		log.Fatalf("subscribe nats: %v", err)
	}
	defer func() { _ = sub.Unsubscribe() }()

	log.Printf("beacon renderer started")
	<-ctx.Done()
}

func renderOnce(ctx context.Context, pool *pgxpool.Pool, client *http.Client, chatURL string, card map[string]any) error {
	cardID, _ := card["id"].(string)
	msgID, _ := card["message_id"].(string)
	body, err := json.Marshal(map[string]any{
		"card_id":   cardID,
		"tenant_id": card["tenant_id"],
		"title":     card["title"],
		"body":      card["body"],
		"version":   card["version"],
	})
	if err != nil {
		return err
	}

	method := http.MethodPost
	endpoint := chatURL + "/messages"
	if msgID != "" {
		method = http.MethodPatch
		endpoint = fmt.Sprintf("%s/messages/%s", chatURL, msgID)
	}

	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		return fmt.Errorf("chat api status %d", resp.StatusCode)
	}

	var chatResp chatResponse
	if err := json.NewDecoder(resp.Body).Decode(&chatResp); err != nil {
		return err
	}
	if chatResp.MessageID != "" && chatResp.MessageID != msgID {
		_, err = pool.Exec(ctx, `UPDATE status_cards SET message_id = $1 WHERE id = $2`, chatResp.MessageID, cardID)
		return err
	}
	return nil
}
