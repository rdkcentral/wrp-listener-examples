// SPDX-FileCopyrightText: 2019 Comcast Cable Communications Management, LLC
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	webhook "github.com/rdkcentral/webhook-schema"
	"github.com/rdkcentral/wrp-go/v3"
	listener "github.com/rdkcentral/wrp-listener"
	"github.com/rdkcentral/wrp-listener-examples/timedListener/interpreter"
	"github.com/spf13/viper"
	"go.uber.org/zap"
)

const (
	applicationName, apiBase = "timedListener", "/api/v1"
)

// RequestConfig is the part of the webhook registration this example lets
// you configure.
type RequestConfig struct {
	ReceiverURL string
	ContentType string
	Secret      string
	Events      []string
	Duration    time.Duration
}

// WebhookConfig for creating the webhook registration
type WebhookConfig struct {
	RegistrationInterval time.Duration
	Timeout              time.Duration
	RegistrationURL      string
	Request              RequestConfig

	// Authorization for the registration request. Bearer wins if both are set.
	Bearer string
	Basic  string
}

// ServerConfig for configuring the listen server
type ServerConfig struct {
	Address string
}

// Config is the central location for the timedListenerConfig
type Config struct {
	Webhook      WebhookConfig
	Server       ServerConfig
	TimeToListen time.Duration
}

// timedListener is only active for the configured time to live
func main() {
	// load configuration with viper
	v := viper.New()
	v.AddConfigPath(".")
	v.SetConfigName(applicationName)
	err := v.ReadInConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to read in viper config: %v\n", err)
		os.Exit(1)
	}
	config := new(Config)
	err = v.Unmarshal(config)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to unmarshal config: %v\n", err)
		os.Exit(1)
	}

	logger, err := zap.NewDevelopment()
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to create logger: %v\n", err)
		os.Exit(1)
	}

	opts := []listener.Option{
		listener.HTTPClient(&http.Client{Timeout: config.Webhook.Timeout}),
		listener.AcceptSHA1(),
		listener.AcceptedSecrets(config.Webhook.Request.Secret),
		listener.Interval(config.Webhook.RegistrationInterval),
	}
	if auth := registrationAuth(config.Webhook); auth != "" {
		opts = append(opts, listener.DecorateRequest(listener.DecoratorFunc(
			func(r *http.Request) error {
				r.Header.Set("Authorization", auth)
				return nil
			},
		)))
	}

	whl, err := listener.New(config.Webhook.RegistrationURL,
		&webhook.RegistrationV1{
			Config: webhook.DeliveryConfig{
				ReceiverURL: config.Webhook.Request.ReceiverURL,
				ContentType: config.Webhook.Request.ContentType,
			},
			Events:   config.Webhook.Request.Events,
			Duration: webhook.CustomDuration(config.Webhook.Request.Duration),
		},
		opts...,
	)
	if err != nil {
		logger.Error("failed to set up the webhook listener", zap.Error(err))
		os.Exit(1)
	}

	// start listening
	http.Handle(apiBase+"/events", authorized(whl, handleEventWithLogger(logger)))
	go func() {
		err := http.ListenAndServe(config.Server.Address, nil) //nolint:gosec // example server without timeouts
		logger.Error("listener stopped", zap.Error(err))
	}()

	// Start (and keep renewing) the webhook registration.
	err = whl.Register(context.Background(), config.Webhook.Request.Secret)
	if err != nil {
		logger.Error("failed to register the webhook", zap.Error(err))
		os.Exit(1)
	}

	// Stop renewing early enough that the last registration has expired by
	// the time TimeToListen is up, then wait for it to run out.
	waitDuration := config.Webhook.RegistrationInterval + config.Webhook.Request.Duration
	time.Sleep(config.TimeToListen - waitDuration)
	whl.Stop()
	time.Sleep(waitDuration)
}

// registrationAuth returns the Authorization header value for the
// registration request, or "" for none.
func registrationAuth(c WebhookConfig) string {
	if c.Bearer != "" {
		return "Bearer " + c.Bearer
	}
	if c.Basic != "" {
		return "Basic " + c.Basic
	}
	return ""
}

// authorized only passes requests through whose signature header matches the
// shared secret.
func authorized(whl *listener.Listener, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, err := whl.Tokenize(r)
		if err == nil {
			err = whl.Authorize(r, token)
		}
		if err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func handleEventWithLogger(logger *zap.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg wrp.Message
		msgBytes, err := io.ReadAll(r.Body)
		defer r.Body.Close()
		if err != nil {
			logger.Error("failed to read body", zap.Error(err))
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		err = wrp.NewDecoderBytes(msgBytes, wrp.Msgpack).Decode(&msg)
		if err != nil {
			logger.Error("failed to decode body", zap.Error(err))
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		// create interpreted event
		event, err := interpreter.NewEvent(msg)
		if err != nil {
			logger.Error("failed to create interpreted event", zap.Error(err))
			w.WriteHeader(http.StatusOK)
			return
		}

		deviceID, err := event.DeviceID()
		if err != nil {
			logger.Error("failed to get device id", zap.Error(err))
			w.WriteHeader(http.StatusOK)
			return
		}
		eventType, err := event.EventType()
		if err != nil {
			logger.Error("failed to get event type", zap.Error(err))
			w.WriteHeader(http.StatusOK)
			return
		}
		fmt.Printf("deviceID: %s, eventType:  %s\n", deviceID, eventType)

		w.WriteHeader(http.StatusOK)
	})
}
