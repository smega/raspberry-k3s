// status-api serves the status page ( status.smega.eu ) from
// api-status.smega.eu:
//
//	/healthz         liveness, and the canary's smoke test
//	/api/status      the checker's results, from its ConfigMap
//	/badge/:slug.svg uptime badges for READMEs
//	/api/nodes       live readings per Pi ( Prometheus )
//	/api/release     the last canary release of the page ( Flagger's metrics )
//	/api/freeze      the error budget policy's deploy freeze
//	/api/traffic     what visitors got over the last day ( Kong's metrics )
//	/api/power       what the cluster draws from the wall ( a metering plug )
//	/api/dora        the four DORA metrics
//	/api/supply-chain the own images running, by digest, and their fixable CVEs
//	/api/drift       updates not running yet, and how long they've waited
//	/api/recovery    measured RPO and RTO: the last backup, the restore test
//
// and /metrics ( the checker's results ) and /metrics/requests ( request
// durations with trace exemplars ) on :9100 for Prometheus. Released as a canary
// ( deployments/18-status-api-canary.yaml ).
package main

import (
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

func main() {
	dataFile := os.Getenv("STATUS_DATA_FILE")
	if dataFile == "" {
		dataFile = "/data/status-data.json"
	}

	initTracing()
	router := gin.New()
	router.Use(gin.Recovery(), tracing(), requestLog(), requestMetrics())

	router.Use(func(c *gin.Context) {
		c.Writer.Header().Set("Access-Control-Allow-Origin", "*")
		c.Writer.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		c.Writer.Header().Set("Access-Control-Allow-Methods", "GET,OPTIONS")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	})

	router.POST("/api/rum", handleRUM)

	router.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"ok":   true,
			"time": time.Now().UTC().Format(time.RFC3339),
		})
	})

	// The status-checker CronJob owns the data shape entirely (uptime%,
	// history, per-service checks) -- this handler just serves whatever
	// JSON it last wrote, byte for byte, rather than re-parsing it into a
	// Go struct the two services would have to keep in sync.
	status := &statusFile{path: dataFile}
	router.GET("/api/status", func(c *gin.Context) {
		plain, gzipped, err := status.get()
		if err != nil {
			log.Printf("could not read data file %s: %v", dataFile, err)
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "status data not available yet"})
			return
		}
		c.Header("Vary", "Accept-Encoding")
		if acceptsGzip(c.GetHeader("Accept-Encoding")) {
			c.Header("Content-Encoding", "gzip")
			c.Data(http.StatusOK, "application/json", gzipped)
			return
		}
		c.Data(http.StatusOK, "application/json", plain)
	})

	router.GET("/badge/:file", func(c *gin.Context) {
		slug, ok := strings.CutSuffix(c.Param("file"), ".svg")
		if !ok {
			c.Status(http.StatusNotFound)
			return
		}
		svc, err := findBadgeService(dataFile, slug)
		if err != nil {
			log.Printf("badge %s: %v", slug, err)
		}
		if err == nil && svc == nil {
			c.Status(http.StatusNotFound)
			return
		}
		value, color := badgeFor(svc)
		// Short cache: GitHub's image proxy and browsers re-fetch every few
		// minutes, matching the 5-minute check cadence.
		c.Header("Cache-Control", "public, max-age=300")
		c.Data(http.StatusOK, "image/svg+xml; charset=utf-8", []byte(renderBadge("uptime", value, color)))
	})

	promURL := os.Getenv("PROMETHEUS_URL")
	if promURL == "" {
		promURL = "http://grafana-kube-prometheus-st-prometheus.monitoring.svc:9090"
	}
	prom := &promClient{base: promURL, http: &http.Client{Timeout: 5 * time.Second, Transport: tracedTransport()}}
	nodes := &nodesCache{prom: prom}
	release := &releaseCache{prom: prom}
	freeze := &freezeCache{prom: prom}
	traffic := &trafficCache{prom: prom}
	power := &powerCache{prom: prom}
	supply := &supplyCache{prom: prom}
	drift := &driftCache{prom: prom}
	dora := &doraCache{prom: prom, commits: &commitTimes{http: &http.Client{Timeout: 5 * time.Second, Transport: tracedTransport()}, known: map[string]int64{}}}

	router.GET("/api/nodes", func(c *gin.Context) {
		resp, err := nodes.get(c.Request.Context())
		if err != nil {
			log.Printf("could not collect node stats: %v", err)
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "node stats not available"})
			return
		}
		c.JSON(http.StatusOK, resp)
	})

	router.GET("/api/release", func(c *gin.Context) {
		resp, err := release.get(c.Request.Context())
		if err != nil {
			log.Printf("could not read the last release: %v", err)
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "release info not available"})
			return
		}
		c.JSON(http.StatusOK, resp)
	})

	router.GET("/api/freeze", func(c *gin.Context) {
		resp, err := freeze.get(c.Request.Context())
		if err != nil {
			log.Printf("could not read the deploy freeze: %v", err)
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "deploy freeze not available"})
			return
		}
		c.JSON(http.StatusOK, resp)
	})

	router.GET("/api/traffic", func(c *gin.Context) {
		resp, err := traffic.get(c.Request.Context())
		if err != nil {
			log.Printf("could not read the traffic numbers: %v", err)
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "traffic numbers not available"})
			return
		}
		c.JSON(http.StatusOK, resp)
	})

	router.GET("/api/power", func(c *gin.Context) {
		resp, err := power.get(c.Request.Context())
		if err != nil {
			log.Printf("could not read the power numbers: %v", err)
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "power numbers not available"})
			return
		}
		c.JSON(http.StatusOK, resp)
	})

	router.GET("/api/recovery", func(c *gin.Context) {
		c.JSON(http.StatusOK, recovery(c.Request.Context(), prom, status))
	})

	router.GET("/api/drift", func(c *gin.Context) {
		resp, err := drift.get(c.Request.Context())
		if err != nil {
			log.Printf("could not read the version drift: %v", err)
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "version drift not available"})
			return
		}
		c.JSON(http.StatusOK, resp)
	})

	router.GET("/api/supply-chain", func(c *gin.Context) {
		resp, err := supply.get(c.Request.Context())
		if err != nil {
			log.Printf("could not read the supply chain: %v", err)
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "supply chain not available"})
			return
		}
		c.JSON(http.StatusOK, resp)
	})

	router.GET("/api/dora", func(c *gin.Context) {
		resp, err := dora.get(c.Request.Context())
		if err != nil {
			log.Printf("could not compute the DORA metrics: %v", err)
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "DORA metrics not available"})
			return
		}
		c.JSON(http.StatusOK, resp)
	})

	go func() {
		mux := http.NewServeMux()
		mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
			writeMetrics(w, dataFile)
		})
		mux.Handle("/metrics/requests", requestMetricsHandler())
		log.Printf("metrics listening on :9100")
		if err := http.ListenAndServe(":9100", mux); err != nil {
			log.Fatalf("metrics server failed: %v", err)
		}
	}()

	addr := ":8080"
	log.Printf("status-api listening on %s", addr)
	if err := router.Run(addr); err != nil {
		log.Fatalf("server failed: %v", err)
	}
}
