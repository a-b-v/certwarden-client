# CertWarden Client

A Go command-line tool to retrieve certificates and private keys from CertWarden API.

## Usage

```bash
certwarden-client --api-url="https://certwarden.example.com" --certificate-api-key="your-api-key" --certificate-name="certificate-name" --path="/path/to/save/directory"
```

### Required Flags

- `--api-url`: CertWarden API URL (e.g., https://certwarden.example.com)
- `--certificate-api-key`: API key for certificate authentication
- `--certificate-name`: Certificate name to download
- `--path`: Local path to save certificates

### Optional Flags

- `--private-key-api-key`: API key for private key authentication (default: same as `--certificate-api-key`)
- `--private-key-name`: Private key name (default: same as `--certificate-name`)
- `--max-retries`: Maximum number of retry attempts (default: 3)
- `--retry-delay`: Initial delay between retries in seconds (default: 2)
- `--pushgateway-url`: Prometheus Pushgateway URL (optional)
- `--metrics-job`: Job name for Prometheus metrics (default: "certwarden-client")
- `--check-expiration`: Check existing certificate expiration (default: true)
- `--skip-renewal-if-valid-for`: Skip renewal if certificate is still valid for more than X days (default: 0, disabled)
- `--combined-pem`: Save as combined PEM file (private key + certificate). Requires `--private-key-name`. Output filename is `<certificate-name>.pem`

### Example

```bash
certwarden-client \
  --api-url="https://certwarden.example.com" \
  --certificate-api-key="your-api-key-here" \
  --certificate-name="mydomain.com" \
  --path="/etc/ssl/certs"
```

### With Custom Private Key Settings

```bash
certwarden-client \
  --api-url="https://certwarden.example.com" \
  --certificate-api-key="your-cert-api-key-here" \
  --certificate-name="mydomain.com" \
  --private-key-api-key="your-private-key-api-key-here" \
  --private-key-name="mydomain.com-key" \
  --path="/etc/ssl/certs"
```

### With Custom Retry Settings

```bash
certwarden-client \
  --api-url="https://certwarden.example.com" \
  --certificate-api-key="your-api-key-here" \
  --certificate-name="mydomain.com" \
  --path="/etc/ssl/certs" \
  --max-retries=5 \
  --retry-delay=3
```

### With Combined PEM File

```bash
certwarden-client \
  --api-url="https://certwarden.example.com" \
  --certificate-api-key="your-api-key-here" \
  --certificate-name="mydomain.com" \
  --private-key-name="mydomain.com-key" \
  --path="/etc/ssl/certs" \
  --combined-pem
```

This will download and save only the combined PEM file (key + certificate) to `/etc/ssl/certs/mydomain.com.pem`.

### With Skip Renewal if Certificate is Still Valid

```bash
certwarden-client \
  --api-url="https://certwarden.example.com" \
  --certificate-api-key="your-api-key-here" \
  --certificate-name="mydomain.com" \
  --path="/etc/ssl/certs" \
  --skip-renewal-if-valid-for=30
```

This will skip the renewal process if the local certificate is still valid for more than 30 days.

### With Prometheus Metrics

```bash
certwarden-client \
  --api-url="https://certwarden.example.com" \
  --certificate-api-key="your-api-key-here" \
  --certificate-name="mydomain.com" \
  --path="/etc/ssl/certs" \
  --pushgateway-url="http://prometheus-pushgateway:9091" \
  --metrics-job="certwarden-client"
```

This will download:
- Private key: `/etc/ssl/certs/mydomain.com.key`
- Certificate: `/etc/ssl/certs/mydomain.com.crt`

Or if `--combined-pem` is specified (requires `--private-key-name`):
- Combined PEM: `/etc/ssl/certs/mydomain.com.pem`

## Docker

```bash
docker run --rm -v /etc/ssl/certs:/certs abvabv/certwardenclient:1.1.0 \
  --api-url="https://certwarden.example.com" \
  --certificate-api-key="your-cert-api-key-here" \
  --certificate-name="mydomain.com" \
  --private-key-api-key="your-private-key-api-key-here" \
  --private-key-name="mydomain.com-key" \
  --path="/certs"
```

## Building

```bash
go build -o certwarden-client main.go
```

## API Endpoints Used

- `GET /certwarden/api/v1/download/privatekeys/[Name]` - Downloads private key
- `GET /certwarden/api/v1/download/certificates/[Name]` - Downloads certificate

Both endpoints require the `X-API-Key` header for authentication.

## Retry Logic

The application implements exponential backoff with jitter:
- Initial delay: `--retry-delay` seconds (default: 2)
- Subsequent delays: `delay * 2^(attempt-1)` with 10% random jitter
- Maximum attempts: `--max-retries` (default: 3)
- Retries on network errors and HTTP failures

## Certificate Expiration Checking

The application can check the expiration date of existing certificates:
- Parses X.509 certificates to extract expiration dates
- Calculates days until expiration
- Displays warning if certificate file cannot be read
- Uses this information for monitoring

## Prometheus Metrics

When `--pushgateway-url` is provided, the application pushes metrics to Prometheus Pushgateway:

### Metrics Exported

- `certwarden_certificate_expiry_days{certificate_name}` - Number of days until certificate expiration
- `certwarden_renewal_status{certificate_name}` - Renewal status (1 = success, 0 = failure)

### Usage

Set up a Prometheus Pushgateway and provide its URL via the `--pushgateway-url` flag. Metrics are pushed after each certificate renewal attempt, providing visibility into certificate lifecycle management.
