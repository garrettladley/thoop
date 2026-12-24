package storage

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"

	pgsqlc "github.com/garrettladley/thoop/internal/postgres/sqlc"
)

const testLiveChannel = notificationsLivePrefix + "1"

// serveSubscriber speaks just enough RESP for a client to subscribe to
// testLiveChannel, then publishes message to it.
func serveSubscriber(conn net.Conn, message string) {
	scanner := bufio.NewScanner(conn)
	for scanner.Scan() {
		var reply string
		switch strings.ToLower(scanner.Text()) {
		case "hello":
			reply = "-ERR unknown command\r\n"
		case "client":
			reply = "+OK\r\n"
		case "ping":
			reply = "*2\r\n$4\r\npong\r\n$0\r\n\r\n"
		case "subscribe":
			reply = "*3\r\n$9\r\nsubscribe\r\n$20\r\n" + testLiveChannel + "\r\n:1\r\n" +
				"*3\r\n$7\r\nmessage\r\n$20\r\n" + testLiveChannel + "\r\n$" + message + "\r\n"
		default:
			continue
		}
		if _, err := io.WriteString(conn, reply); err != nil {
			return
		}
	}
}

// Redis drops messages published while a subscriber is disconnected, so the
// subscription must end for the client to catch up instead of silently resuming.
func TestHybridNotificationStore_SubscribeEndsOnReconnect(t *testing.T) {
	t.Parallel()

	conns := make(chan net.Conn, 10)
	client := redis.NewClient(&redis.Options{
		Protocol:        2,
		DisableIdentity: true,
		Dialer: func(context.Context, string, string) (net.Conn, error) {
			clientConn, serverConn := net.Pipe()
			go serveSubscriber(serverConn, "10\r\n{\"id\": 7 }")
			conns <- serverConn
			return clientConn, nil
		},
	})
	defer func() { _ = client.Close() }()

	store := &HybridNotificationStore{redis: client}
	notifications, unsubscribe, err := store.Subscribe(t.Context(), 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer unsubscribe()

	select {
	case n := <-notifications:
		if n.ID != 7 {
			t.Fatalf("notification ID = %d, want 7", n.ID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no notification received")
	}

	_ = (<-conns).Close()

	select {
	case n, ok := <-notifications:
		if ok {
			t.Errorf("expected the subscription to end, got notification %d", n.ID)
		}
	case <-time.After(5 * time.Second):
		t.Error("expected the subscription to end after a reconnect")
	}
}

// insertDB fails every insert with err, or returns an ID if it is nil.
type insertDB struct {
	pgsqlc.DBTX
	err error
}

func (db insertDB) QueryRow(context.Context, string, ...any) pgx.Row { return db }

func (db insertDB) Scan(dest ...any) error {
	if db.err == nil {
		*dest[0].(**int64) = new(int64(1))
	}
	return db.err
}

// An error makes WHOOP redeliver, which only helps if the event was not stored and
// could be later.
func TestHybridNotificationStore_AddErrors(t *testing.T) {
	t.Parallel()

	errDown := errors.New("connection refused")
	client := redis.NewClient(&redis.Options{
		MaxRetries: -1,
		Dialer:     func(context.Context, string, string) (net.Conn, error) { return nil, errDown },
	})
	t.Cleanup(func() { _ = client.Close() })

	tests := []struct {
		name      string
		insertErr error
		want      error
	}{
		{name: "database down", insertErr: errDown, want: errDown},
		{name: "unknown user", insertErr: &pgconn.PgError{Code: foreignKeyViolation}},
		{name: "stored but not published"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			store := &HybridNotificationStore{queries: pgsqlc.New(insertDB{err: tt.insertErr}), redis: client}
			if err := store.Add(t.Context(), 1, Notification{TraceID: "t"}); !errors.Is(err, tt.want) {
				t.Errorf("Add() = %v, want %v", err, tt.want)
			}
		})
	}
}
