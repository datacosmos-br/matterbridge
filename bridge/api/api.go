package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/olahol/melody"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/mitchellh/mapstructure"
	ring "github.com/zfjagann/golang-ring"
)

// apiChannel is the channel and protocol name of messages entering through this bridge.
const apiChannel = "api"

type API struct {
	Messages ring.Ring
	sync.RWMutex
	*bridge.Config
	mrouter *melody.Melody
	echo    *echo.Echo

	// streams holds one queue per connected /api/stream client; Send
	// broadcasts to every queue instead of clients competing for Messages.
	streams map[chan []byte]struct{}
}

// streamQueueSize bounds the messages waiting for one slow /api/stream client.
const streamQueueSize = 100

type Message struct {
	Text     string `json:"text"`
	Username string `json:"username"`
	UserID   string `json:"userid"`
	Avatar   string `json:"avatar"`
	Gateway  string `json:"gateway"`
	Channel  string `json:"channel"`
}

func New(cfg *bridge.Config) bridge.Bridger {
	b := &API{Config: cfg}
	e := echo.New()
	b.echo = e
	e.HideBanner = true
	e.HidePort = true

	b.mrouter = melody.New()
	b.mrouter.HandleMessage(func(_ *melody.Session, msg []byte) {
		message := config.Message{}

		// Default value for Channel, might get overridden
		message.Channel = apiChannel

		err := json.Unmarshal(msg, &message)
		if err != nil {
			b.Log.Errorf("failed to decode message from byte[] '%s'", string(msg))
			return
		}

		b.handleWebsocketMessage(message)
	})
	b.mrouter.HandleConnect(func(session *melody.Session) {
		greet := b.getGreeting()
		data, err := json.Marshal(greet)
		if err != nil {
			b.Log.Errorf("failed to encode message '%v'", greet)
			return
		}
		err = session.Write(data)
		if err != nil {
			b.Log.Errorf("failed to write message '%s'", string(data))
			return
		}
		// TODO: send message history buffer from `b.Messages` here
	})

	b.Messages = ring.Ring{}
	if b.GetInt("Buffer") != 0 {
		b.Messages.SetCapacity(b.GetInt("Buffer"))
	}
	if b.GetString("Token") != "" {
		e.Use(middleware.KeyAuth(func(key string, c echo.Context) (bool, error) {
			return key == b.GetString("Token"), nil
		}))
	}

	// Set RemoteNickFormat to a sane default
	if !b.IsKeySet("RemoteNickFormat") {
		b.Log.Debugln("RemoteNickFormat is unset, defaulting to \"{NICK}\"")
		b.Config.Config.Viper().Set(b.GetConfigKey("RemoteNickFormat"), "{NICK}")
	}

	e.GET("/api/health", b.handleHealthcheck)
	e.GET("/api/messages", b.handleMessages)
	e.GET("/api/gateways", b.handleGateways)
	e.GET("/api/stream", b.handleStream)
	e.GET("/api/websocket", b.handleWebsocket)
	e.POST("/api/message", b.handlePostMessage)
	go func() {
		if b.GetString("BindAddress") == "" {
			b.Log.Fatalf("No BindAddress configured.")
		}
		b.Log.Infof("Listening on %s", b.GetString("BindAddress"))

		err := e.Start(b.GetString("BindAddress"))
		if !errors.Is(err, http.ErrServerClosed) {
			b.Log.Fatal(err)
		}
	}()
	return b
}

func (b *API) Connect() error {
	return nil
}

// Disconnect stops the HTTP server started by New.
func (b *API) Disconnect() error {
	return b.echo.Shutdown(context.Background())
}

func (b *API) JoinChannel(channel config.ChannelInfo) error {
	return nil
}

func (b *API) Send(msg config.Message) (string, error) {
	b.Lock()
	defer b.Unlock()
	// ignore delete messages
	if msg.Event == config.EventMsgDelete {
		return "", nil
	}
	b.Log.Debugf("enqueueing message from %s on ring buffer", msg.Username)
	b.Messages.Enqueue(msg)

	data, err := json.Marshal(msg)
	if err != nil {
		b.Log.Errorf("failed to encode message  '%s'", msg)
	}

	// Every stream queue receives this same line, so no consumer may modify it.
	line := slices.Concat(data, []byte("\n"))

	for queue := range b.streams {
		select {
		case queue <- line:
		default:
			// The queue is full: drop its oldest message to make room. Send
			// holds b.Lock and is the only producer, so the second send
			// always finds a free slot.
			b.Log.Warnf("dropping the oldest queued message for a slow stream client to deliver one from %s", msg.Username)

			select {
			case <-queue:
			default:
			}

			select {
			case queue <- line:
			default:
			}
		}
	}

	_ = b.mrouter.Broadcast(data)
	return "", nil
}

func (b *API) handleHealthcheck(c echo.Context) error {
	return c.String(http.StatusOK, "OK")
}

func (b *API) handlePostMessage(c echo.Context) error {
	message := config.Message{}

	// Default value for Channel, might get overridden
	message.Channel = apiChannel

	if err := c.Bind(&message); err != nil {
		return err
	}

	// these values are fixed
	message.Protocol = apiChannel
	message.Account = b.Account
	message.Timestamp = time.Now()

	err := assignMessageID(&message)
	if errors.Is(err, errDeleteWithoutID) {
		return echo.NewHTTPError(http.StatusBadRequest, err.Error())
	}

	if err != nil {
		return err
	}

	var (
		fm map[string]any
		ds string
		ok bool
	)

	for i, f := range message.Extra["file"] {
		fi := config.FileInfo{}

		if fm, ok = f.(map[string]any); !ok {
			return echo.NewHTTPError(http.StatusInternalServerError, "invalid format for extra")
		}
		err := mapstructure.Decode(fm, &fi)
		if err != nil {
			if !strings.Contains(err.Error(), "got string") {
				return err
			}
		}
		// mapstructure doesn't decode base64 into []byte, so it must be done manually for fi.Data
		if ds, ok = fm["Data"].(string); !ok {
			return echo.NewHTTPError(http.StatusInternalServerError, "invalid format for data")
		}

		data, err := base64.StdEncoding.DecodeString(ds)
		if err != nil {
			return err
		}
		fi.Data = &data
		message.Extra["file"][i] = fi
	}

	b.Log.Debugf("Sending message from %s on %s to gateway", message.Username, apiChannel)
	b.Remote <- message
	return c.JSON(http.StatusOK, message)
}

func (b *API) handleMessages(c echo.Context) error {
	b.Lock()
	defer b.Unlock()
	c.JSONPretty(http.StatusOK, b.Messages.Values(), " ")
	b.Messages = ring.Ring{}
	return nil
}

func (b *API) getGreeting() config.Message {
	return config.Message{
		Event:     config.EventAPIConnected,
		Timestamp: time.Now(),
	}
}

func (b *API) handleStream(c echo.Context) error {
	// Subscribe before greeting, so no message sent once the client has the
	// greeting is missed.
	queue := b.subscribe()
	defer b.unsubscribe(queue)

	c.Response().Header().Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	c.Response().WriteHeader(http.StatusOK)

	greet := b.getGreeting()
	if err := json.NewEncoder(c.Response()).Encode(greet); err != nil {
		return err
	}

	c.Response().Flush()

	for {
		select {
		case data := <-queue:
			_, err := c.Response().Write(data)
			if err != nil {
				return err
			}

			c.Response().Flush()
		case <-c.Request().Context().Done():
			return nil
		}
	}
}

// subscribe registers a queue that receives every message sent after it, as
// a newline-terminated JSON line shared with the other queues.
func (b *API) subscribe() chan []byte {
	queue := make(chan []byte, streamQueueSize)

	b.Lock()
	defer b.Unlock()

	if b.streams == nil {
		b.streams = make(map[chan []byte]struct{})
	}

	b.streams[queue] = struct{}{}

	return queue
}

// unsubscribe stops delivering messages to queue.
func (b *API) unsubscribe(queue chan []byte) {
	b.Lock()
	defer b.Unlock()

	delete(b.streams, queue)
}

func (b *API) handleWebsocketMessage(message config.Message) {
	message.Protocol = apiChannel
	message.Account = b.Account
	message.Timestamp = time.Now()

	err := assignMessageID(&message)
	if err != nil {
		b.Log.Errorf("failed to assign an ID to message from %s: %s", message.Username, err)
		return
	}

	data, err := json.Marshal(message)
	if err != nil {
		b.Log.Errorf("failed to encode message for loopback '%v'", message)
		return
	}
	// Echo to the sender too, so it learns the ID assigned to its message.
	_ = b.mrouter.Broadcast(data)

	b.Log.Debugf("Sending websocket message from %s on %s to gateway", message.Username, apiChannel)
	b.Remote <- message
}

func (b *API) handleWebsocket(c echo.Context) error {
	err := b.mrouter.HandleRequest(c.Response(), c.Request())
	if err != nil {
		b.Log.Errorf("error in websocket handling  '%v'", err)
		return err
	}

	return nil
}
