package main

import (
	"fmt"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"sync/atomic"
	"time"

	"gopkg.in/yaml.v3"
)

type HealthConfig struct {
	Interval int    `yaml:"interval"`
	Failure  int    `yaml:"failure"`
	Endpoint string `yaml:"endpoint"`
}

type Config struct {
	Servers []string     `yaml:"servers"`
	Health  HealthConfig `yaml:"health"`
}

func ReadConfig() (Config, error) {
	data, err := os.ReadFile("proxy.yaml")
	if err != nil {
		log.Fatal(err)
	}

	var cfg Config
	err = yaml.Unmarshal(data, &cfg)
	if err != nil {
		log.Fatal(err)
	}
	return cfg, err
}

type Backend struct {
	URL         *url.URL
	Proxy       *httputil.ReverseProxy
	Alive       bool
	FailCount   int
	HealthCheck string
}

func (backend *Backend) healthCheck() {
	resp, err := http.Get(backend.URL.String() + backend.HealthCheck)
	if err != nil || resp.StatusCode != 200 {
		backend.FailCount = backend.FailCount + 1
		if backend.FailCount >= 3 {
			backend.Alive = false
		}
	} else {
		backend.FailCount = 0
		backend.Alive = true
	}
	if resp != nil {
		resp.Body.Close()
	}
}

type BackendServers struct {
	Servers []*Backend
	counter uint64
}

func (bs BackendServers) getNextHealthyBackend() *Backend {
	for i := 0; i < len(bs.Servers); i++ {
		idx := int(atomic.AddUint64(&bs.counter, 1)) % len(bs.Servers)
		if bs.Servers[idx].Alive {
			return bs.Servers[idx]
		}
	}
	return nil
}

func (bs *BackendServers) startHealthCheck() {
	ticker := time.NewTicker(2 * time.Second)
	for {
		<-ticker.C
		for _, b := range bs.Servers {
			go b.healthCheck()
		}
	}
}

func GetEnvVariable(key string, defaultValue string) string {
	value := os.Getenv(key)
	if value == "" {
		return defaultValue
	} else {
		return value
	}
}

func main() {
	confg, err := ReadConfig()
	if err != nil {
		panic(err)
	}

	bb := BackendServers{
		Servers: make([]*Backend, 0),
	}

	for _, s := range confg.Servers {
		url, _ := url.Parse(s)
		bb.Servers = append(bb.Servers, &Backend{
			URL:         url,
			Proxy:       httputil.NewSingleHostReverseProxy(url),
			Alive:       true,
			FailCount:   0,
			HealthCheck: confg.Health.Endpoint,
		})
	}
	go bb.startHealthCheck()

	handler := func() func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) {
			be := bb.getNextHealthyBackend()
			r.Host = be.URL.Host
			be.Proxy.ServeHTTP(w, r)
		}
	}

	http.HandleFunc("/", handler())
	err = http.ListenAndServe(fmt.Sprintf(":%s", GetEnvVariable("PORT", "8080")), nil)
	log.Println("server on ", GetEnvVariable("PORT", "8080"))
	if err != nil {
		panic(err)
	}
}
