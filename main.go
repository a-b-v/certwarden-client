package main

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/push"
	"github.com/spf13/cobra"
)

type Config struct {
	APIURL                string
	CertificateAPIKey     string
	PrivateKeyAPIKey      string
	PrivateKeyName        string
	CertificateName       string
	Path                  string
	MaxRetries            int
	RetryDelay            int
	PushgatewayURL        string
	MetricsJob            string
	CheckExpiration       bool
	SkipRenewalIfValidFor int
	CombinedPem           bool
}

var (
	certExpiryGauge = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "certwarden_certificate_expiry_days",
			Help: "Number of days until certificate expiration",
		},
		[]string{"certificate_name"},
	)

	renewalStatusGauge = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "certwarden_renewal_status",
			Help: "Certificate renewal status (1 = success, 0 = failure)",
		},
		[]string{"certificate_name"},
	)
)

func init() {
	prometheus.MustRegister(certExpiryGauge)
	prometheus.MustRegister(renewalStatusGauge)
}

func main() {
	var config Config

	var rootCmd = &cobra.Command{
		Use:   "certwarden-client",
		Short: "Retrieve certificates and private keys from CertWarden API",
		Long:  "A command-line tool to download certificates and private keys from CertWarden API and save them to a local directory.",
		Run: func(cmd *cobra.Command, args []string) {
			if err := validateConfig(config); err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}

			// Check existing certificate expiration if requested
			var daysUntilExpiry int
			if config.CheckExpiration || config.SkipRenewalIfValidFor > 0 {
				var certPath string
				if config.CombinedPem {
					certPath = filepath.Join(config.Path, config.CertificateName+".pem")
				} else {
					certPath = filepath.Join(config.Path, config.CertificateName+".crt")
				}
				days, err := checkCertificateExpiry(certPath)
				if err != nil {
					fmt.Printf("Warning: Could not check certificate expiration: %v\n", err)
				} else {
					daysUntilExpiry = days
					fmt.Printf("Certificate expires in %d days\n", days)

					// Skip renewal if certificate is still valid for more than the specified days
					if config.SkipRenewalIfValidFor > 0 && daysUntilExpiry > config.SkipRenewalIfValidFor {
						fmt.Printf("Certificate is still valid for %d days (threshold: %d), skipping renewal\n", daysUntilExpiry, config.SkipRenewalIfValidFor)

						// Send success metric (no renewal needed)
						if config.PushgatewayURL != "" {
							renewalStatusGauge.WithLabelValues(config.CertificateName).Set(1)
							sendMetrics(config, daysUntilExpiry)
						}
						return
					}
				}
			}

			// Download certificates
			err := downloadCertificates(config)
			if err != nil {
				// Send failure metric
				if config.PushgatewayURL != "" {
					renewalStatusGauge.WithLabelValues(config.CertificateName).Set(0)
					sendMetrics(config, daysUntilExpiry)
				}
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}

			// Send success metric
			if config.PushgatewayURL != "" {
				renewalStatusGauge.WithLabelValues(config.CertificateName).Set(1)
				sendMetrics(config, daysUntilExpiry)
			}

			fmt.Println("Certificates and private keys downloaded successfully!")
		},
	}

	rootCmd.Flags().StringVar(&config.APIURL, "api-url", "", "CertWarden API URL (e.g., https://certwarden.example.com)")
	rootCmd.Flags().StringVar(&config.CertificateAPIKey, "certificate-api-key", "", "API key for certificate authentication")
	rootCmd.Flags().StringVar(&config.PrivateKeyAPIKey, "private-key-api-key", "", "API key for private key authentication (optional, defaults to certificate API key)")
	rootCmd.Flags().StringVar(&config.PrivateKeyName, "private-key-name", "", "Private key name (optional, defaults to certificate name)")
	rootCmd.Flags().StringVar(&config.CertificateName, "certificate-name", "", "Certificate name")
	rootCmd.Flags().StringVar(&config.Path, "path", "", "Local path to save certificates")
	rootCmd.Flags().IntVar(&config.MaxRetries, "max-retries", 3, "Maximum number of retry attempts")
	rootCmd.Flags().IntVar(&config.RetryDelay, "retry-delay", 2, "Initial delay between retries in seconds")
	rootCmd.Flags().StringVar(&config.PushgatewayURL, "pushgateway-url", "", "Prometheus Pushgateway URL (optional)")
	rootCmd.Flags().StringVar(&config.MetricsJob, "metrics-job", "certwarden-client", "Job name for Prometheus metrics")
	rootCmd.Flags().BoolVar(&config.CheckExpiration, "check-expiration", true, "Check existing certificate expiration")
	rootCmd.Flags().IntVar(&config.SkipRenewalIfValidFor, "skip-renewal-if-valid-for", 0, "Skip renewal if certificate is still valid for more than X days (default: 0, disabled)")
	rootCmd.Flags().BoolVar(&config.CombinedPem, "combined-pem", false, "Save as combined PEM file (requires --private-key-name)")

	rootCmd.MarkFlagRequired("api-url")
	rootCmd.MarkFlagRequired("certificate-api-key")
	rootCmd.MarkFlagRequired("certificate-name")
	rootCmd.MarkFlagRequired("path")

	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func validateConfig(config Config) error {
	if config.APIURL == "" {
		return fmt.Errorf("API URL is required")
	}
	if config.CertificateAPIKey == "" {
		return fmt.Errorf("certificate API key is required")
	}
	if config.CertificateName == "" {
		return fmt.Errorf("certificate name is required")
	}
	if config.Path == "" {
		return fmt.Errorf("local path is required")
	}
	if config.CombinedPem && config.PrivateKeyName == "" {
		return fmt.Errorf("private-key-name is required when using --combined-pem")
	}

	// Validate URL format
	if _, err := url.Parse(config.APIURL); err != nil {
		return fmt.Errorf("invalid API URL format: %v", err)
	}

	// Create directory if it doesn't exist
	if err := os.MkdirAll(config.Path, 0755); err != nil {
		return fmt.Errorf("failed to create directory: %v", err)
	}

	return nil
}

func downloadCertificates(config Config) error {
	client := &http.Client{}

	// Use private key API key if provided, otherwise use certificate API key
	privateKeyAPIKey := config.PrivateKeyAPIKey
	if privateKeyAPIKey == "" {
		privateKeyAPIKey = config.CertificateAPIKey
	}

	// Use private key name if provided, otherwise use certificate name
	privateKeyName := config.PrivateKeyName
	if privateKeyName == "" {
		privateKeyName = config.CertificateName
	}

	// Download private key
	keyURL := fmt.Sprintf("%s/certwarden/api/v1/download/privatekeys/%s", config.APIURL, privateKeyName)

	// Use temporary paths if we need to combine, otherwise use final paths
	var keyPath, certPath string
	if config.CombinedPem {
		keyPath = filepath.Join(config.Path, config.CertificateName+".key.tmp")
		certPath = filepath.Join(config.Path, config.CertificateName+".crt.tmp")
	} else {
		keyPath = filepath.Join(config.Path, config.CertificateName+".key")
		certPath = filepath.Join(config.Path, config.CertificateName+".crt")
	}

	if err := downloadFileWithRetry(client, keyURL, privateKeyAPIKey, keyPath, config.MaxRetries, config.RetryDelay); err != nil {
		return fmt.Errorf("failed to download private key: %v", err)
	}

	// Download certificate
	certURL := fmt.Sprintf("%s/certwarden/api/v1/download/certificates/%s", config.APIURL, config.CertificateName)
	if err := downloadFileWithRetry(client, certURL, config.CertificateAPIKey, certPath, config.MaxRetries, config.RetryDelay); err != nil {
		return fmt.Errorf("failed to download certificate: %v", err)
	}

	// Create combined PEM file if requested
	if config.CombinedPem {
		combinedPath := filepath.Join(config.Path, config.CertificateName+".pem")
		if err := createCombinedPEM(keyPath, certPath, combinedPath); err != nil {
			return fmt.Errorf("failed to create combined PEM file: %v", err)
		}
		fmt.Printf("Created combined PEM: %s\n", combinedPath)

		// Clean up temporary files
		os.Remove(keyPath)
		os.Remove(certPath)
	}

	return nil
}

func downloadFile(client *http.Client, url, apiKey, filePath string) error {
	return downloadFileWithRetry(client, url, apiKey, filePath, 3, 2)
}

func downloadFileWithRetry(client *http.Client, url, apiKey, filePath string, maxRetries int, retryDelay int) error {
	var lastErr error

	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			delay := time.Duration(retryDelay*int(math.Pow(2, float64(attempt-1)))) * time.Second
			jitter := time.Duration(rand.Float64() * float64(delay) * 0.1)
			time.Sleep(delay + jitter)
			fmt.Printf("Retry attempt %d/%d for %s\n", attempt, maxRetries, filePath)
		}

		err := attemptDownload(client, url, apiKey, filePath)
		if err == nil {
			fmt.Printf("Downloaded: %s\n", filePath)
			return nil
		}

		lastErr = err
		fmt.Printf("Attempt %d failed: %v\n", attempt+1, err)
	}

	return fmt.Errorf("failed after %d attempts: %v", maxRetries+1, lastErr)
}

func attemptDownload(client *http.Client, url, apiKey, filePath string) error {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return err
	}

	req.Header.Set("X-API-Key", apiKey)

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP request failed with status: %s", resp.Status)
	}

	file, err := os.Create(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	_, err = io.Copy(file, resp.Body)
	if err != nil {
		return err
	}

	return nil
}

func checkCertificateExpiry(certPath string) (int, error) {
	certData, err := os.ReadFile(certPath)
	if err != nil {
		return 0, fmt.Errorf("failed to read certificate file: %v", err)
	}

	block, _ := pem.Decode(certData)
	if block == nil {
		return 0, fmt.Errorf("failed to decode PEM certificate")
	}

	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return 0, fmt.Errorf("failed to parse certificate: %v", err)
	}

	daysUntilExpiry := int(cert.NotAfter.Sub(time.Now()).Hours() / 24)
	return daysUntilExpiry, nil
}

func sendMetrics(config Config, daysUntilExpiry int) error {
	if config.PushgatewayURL == "" {
		return nil
	}

	// Set expiry metric
	if daysUntilExpiry > 0 {
		certExpiryGauge.WithLabelValues(config.CertificateName).Set(float64(daysUntilExpiry))
	}

	// Push metrics to Pushgateway
	pusher := push.New(config.PushgatewayURL, config.MetricsJob).
		Collector(certExpiryGauge).
		Collector(renewalStatusGauge)

	err := pusher.Push()
	if err != nil {
		return fmt.Errorf("failed to push metrics to Prometheus Pushgateway: %v", err)
	}

	fmt.Printf("Metrics pushed to Prometheus Pushgateway: %s\n", config.PushgatewayURL)
	return nil
}

func createCombinedPEM(keyPath, certPath, outputPath string) error {
	keyData, err := os.ReadFile(keyPath)
	if err != nil {
		return fmt.Errorf("failed to read key file: %w", err)
	}

	certData, err := os.ReadFile(certPath)
	if err != nil {
		return fmt.Errorf("failed to read certificate file: %w", err)
	}

	combinedData := append(keyData, certData...)

	if err := os.WriteFile(outputPath, combinedData, 0600); err != nil {
		return fmt.Errorf("failed to write combined PEM file: %w", err)
	}

	return nil
}
