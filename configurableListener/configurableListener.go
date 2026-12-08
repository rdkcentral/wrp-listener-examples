// SPDX-FileCopyrightText: 2019 Comcast Cable Communications Management, LLC
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"time"

	webhook "github.com/rdkcentral/webhook-schema"
	listener "github.com/rdkcentral/wrp-listener"
	"github.com/spf13/viper"
)

const (
	applicationName = "configurableListener"
)

// WebhookRequest is the part of the webhook registration this example lets
// you configure.
type WebhookRequest struct {
	ReceiverURL string
	Secret      string
	Events      []string
	Duration    time.Duration
}

type Config struct {
	WebhookRequest              WebhookRequest
	WebhookRegistrationURL      string
	WebhookRegistrationAuth     string
	WebhookTimeout              time.Duration
	WebhookRegistrationInterval time.Duration
	Port                        string
	Endpoint                    string
	ResponseCode                int
}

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

	opts := []listener.Option{
		listener.HTTPClient(&http.Client{Timeout: config.WebhookTimeout}),
		listener.AcceptSHA1(),
		listener.AcceptedSecrets(config.WebhookRequest.Secret),
		listener.Interval(config.WebhookRegistrationInterval),
	}
	if config.WebhookRegistrationAuth != "" {
		opts = append(opts, listener.DecorateRequest(listener.DecoratorFunc(
			func(r *http.Request) error {
				r.Header.Set("Authorization", config.WebhookRegistrationAuth)
				return nil
			},
		)))
	}

	whl, err := listener.New(config.WebhookRegistrationURL,
		&webhook.RegistrationV1{
			Config: webhook.DeliveryConfig{
				ReceiverURL: config.WebhookRequest.ReceiverURL,
			},
			Events:   config.WebhookRequest.Events,
			Duration: webhook.CustomDuration(config.WebhookRequest.Duration),
		},
		opts...,
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to set up the webhook listener: %v\n", err)
		os.Exit(1)
	}

	// Start (and keep renewing) the webhook registration.
	err = whl.Register(context.Background(), config.WebhookRequest.Secret)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to register the webhook: %v\n", err)
		os.Exit(1)
	}
	defer whl.Stop()

	http.Handle(config.Endpoint, authorized(whl, returnStatus(config.ResponseCode)))
	err = http.ListenAndServe(config.Port, nil) //nolint:gosec // example server without timeouts
	if err != nil {
		fmt.Fprintf(os.Stderr, "error serving http requests: %v\n", err)
		os.Exit(1)
	}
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

func returnStatus(code int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Println("received http request")
		w.WriteHeader(code)
	})
}
