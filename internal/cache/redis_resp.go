package cache

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

var ErrRedisMiss = errors.New("redis key not found")

// RedisRESPClient is a minimal zero-dependency RESP2 client used as an optional L2
// distributed cache when REDIS_ADDR is configured.
type RedisRESPClient struct {
	addr     string
	password string
	timeout  time.Duration
}

func NewRedisRESPClient(addr, password string) *RedisRESPClient {
	return &RedisRESPClient{
		addr:     addr,
		password: password,
		timeout:  300 * time.Millisecond,
	}
}

func (r *RedisRESPClient) Ping() error {
	resp, err := r.roundTrip("PING")
	if err != nil {
		return err
	}
	if resp != "PONG" {
		return fmt.Errorf("unexpected redis ping response: %q", resp)
	}
	return nil
}

func (r *RedisRESPClient) Get(key string) (string, error) {
	return r.roundTrip("GET", key)
}

func (r *RedisRESPClient) SetEX(key, val string, ttl time.Duration) error {
	secs := int(ttl.Seconds())
	if secs < 1 {
		secs = 1
	}
	_, err := r.roundTrip("SETEX", key, strconv.Itoa(secs), val)
	return err
}

func (r *RedisRESPClient) Del(key string) error {
	_, err := r.roundTrip("DEL", key)
	return err
}

func (r *RedisRESPClient) roundTrip(args ...string) (string, error) {
	conn, err := net.DialTimeout("tcp", r.addr, r.timeout)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(r.timeout))

	reader := bufio.NewReader(conn)
	if r.password != "" {
		if err := writeRESP(conn, "AUTH", r.password); err != nil {
			return "", err
		}
		if _, err := readRESP(reader); err != nil {
			return "", err
		}
	}

	if err := writeRESP(conn, args...); err != nil {
		return "", err
	}
	return readRESP(reader)
}

func writeRESP(w io.Writer, args ...string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "*%d\r\n", len(args))
	for _, arg := range args {
		fmt.Fprintf(&b, "$%d\r\n%s\r\n", len(arg), arg)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func readRESP(r *bufio.Reader) (string, error) {
	prefix, err := r.ReadByte()
	if err != nil {
		return "", err
	}
	line, err := r.ReadString('\n')
	if err != nil {
		return "", err
	}
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")

	switch prefix {
	case '+', ':':
		return line, nil
	case '-':
		return "", errors.New(line)
	case '$':
		n, err := strconv.Atoi(line)
		if err != nil {
			return "", err
		}
		if n < 0 {
			return "", ErrRedisMiss
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", err
		}
		return string(buf[:n]), nil
	default:
		return "", fmt.Errorf("unsupported RESP prefix %q", prefix)
	}
}
