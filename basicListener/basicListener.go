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
)

const (
	registrationURL = "http://tr1d1um:6100/api/v3/hook"
	receiverURL     = "http://listener-example:7100/events"
	sharedSecret    = "secret1234"

	// This Basic Auth credential is intended for local testing only.
	// Change this.
	registrationAuth = "Basic dXNlcjpwYXNz"
)

func main() {
	whl, err := listener.New(registrationURL,
		&webhook.RegistrationV1{
			Config: webhook.DeliveryConfig{
				ReceiverURL: receiverURL,
			},
			Events:   []string{".*"},
			Duration: webhook.CustomDuration(time.Minute),
		},
		listener.HTTPClient(&http.Client{Timeout: 5 * time.Second}),
		listener.DecorateRequest(listener.DecoratorFunc(
			func(r *http.Request) error {
				r.Header.Set("Authorization", registrationAuth)
				return nil
			},
		)),
		listener.AcceptSHA1(),
		listener.AcceptedSecrets(sharedSecret),
		listener.Interval(55*time.Second),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to set up the webhook listener: %v\n", err)
		os.Exit(1)
	}

	// Start (and keep renewing) the webhook registration.
	err = whl.Register(context.Background(), sharedSecret)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to register the webhook: %v\n", err)
		os.Exit(1)
	}
	defer whl.Stop()

	http.Handle("/events", authorized(whl, http.HandlerFunc(return200)))
	err = http.ListenAndServe(":7100", nil) //nolint:gosec // example server without timeouts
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

func return200(w http.ResponseWriter, _ *http.Request) {
	fmt.Println("received http request")
	w.WriteHeader(http.StatusOK)
}
