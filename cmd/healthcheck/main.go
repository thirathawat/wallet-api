// Command healthcheck probes the local Compose API for readiness.
package main

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"
)

func main() {
	if err := checkReadiness("http://127.0.0.1:1323"); err != nil {
		log.Fatal(err)
	}
}

func checkReadiness(baseURL string) error {
	const readinessPath = "/readyz"
	client := http.Client{
		Timeout: 3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(baseURL + readinessPath)
	if err != nil {
		return err
	}
	var statusErr error
	if resp.StatusCode != http.StatusNoContent {
		statusErr = fmt.Errorf("GET %s returned %s", readinessPath, resp.Status)
	}
	return errors.Join(statusErr, resp.Body.Close())
}
