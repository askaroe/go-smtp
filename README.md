# go-smtp

A small REST API in Go that sends email through an SMTP server, such as Office 365.
It builds the MIME message itself and uses the standard library's `net/smtp` to deliver it.

## What it does

- Sends plain text, HTML, or both in one message, so the mail client can choose.
- Sends files as attachments, from JSON or from a form upload.
- Supports To, Cc, Bcc and extra headers. Bcc recipients never appear in the message.
- Encrypts the connection with STARTTLS when the server offers it, and checks the certificate.
- Logs in with the `LOGIN` method, which `net/smtp` doesn't include, and never sends the
  password over an unencrypted connection.

## Run it

You need Go 1.24.10 or later and an SMTP account.

1. Create `config/config.json`. Git ignores this file, so your password stays out of the repository:

   ```json
   {
     "port": "8080",
     "smtp_host": "smtp.office365.com",
     "smtp_port": "587",
     "username": "you@example.com",
     "password": "your-password",
     "timeout": 5000000000
   }
   ```

   | Field | Meaning |
   |---|---|
   | `port` | port the API listens on, on all interfaces |
   | `smtp_host`, `smtp_port` | the SMTP server |
   | `username`, `password` | the mailbox login |
   | `from` | the From address, such as `Reports <reports@example.com>`; `username` if left out. The mailbox must be allowed to send from it |
   | `timeout` | time limit for connecting, in nanoseconds; 5 seconds if left out |

   After connecting, the API waits up to a minute for each reply from the SMTP server. It also
   stops if the client closes the request.

2. Start the server:

   ```bash
   go run .
   ```

   To use a configuration file from another place, set `config`: `config=/path/to/config.json go run .`

`GET /health` shows that it is up, and Swagger UI is at `/swagger/index.html`.

## Send an email

```bash
curl localhost:8080/api/v1/send-email \
  -H 'Content-Type: application/json' \
  -d '{"to": ["ada@example.com"], "subject": "Hello", "text": "Plain text", "html": "<p>HTML</p>"}'
```

With a file:

```bash
curl localhost:8080/api/v1/send-email-with-file \
  -F 'json={"to": ["ada@example.com"], "subject": "Report", "text": "Attached."}' \
  -F file=@report.pdf
```

A message needs at least one recipient, a subject, and a text or HTML body.
The API answers 400 when it can't read the request, and 500 when the message is
incomplete or can't be sent. Line breaks in the subject, addresses, headers or file names are
refused, because they could be used to add headers.

## Structure

```
main.go              wiring and startup
config/              JSON configuration
docs/                generated Swagger files
internal/
  router/            routes and middleware
  handlers/          request parsing and responses
  sender/            MIME messages, SMTP delivery and LOGIN authentication
  server/            HTTP server and graceful shutdown
pkg/utils/           logger
```

The handlers use the sender through an interface, so they can be tested without sending email.

## Tests

```bash
go test -race ./...
```

The tests need no SMTP account or network. A small fake SMTP server checks delivery, refused
recipients and untrusted certificates. Messages are parsed back with Go's own mail packages to
check their structure. A complete login over TLS is not covered, because the sender only accepts
certificates that the system trusts.

## Known limitations

- **The API has no authentication.** Anyone who can reach it can send email from the configured
  account, so run it only on a network you trust.
- **Encryption depends on the server.** If it offers neither STARTTLS nor a login, the message is
  sent unencrypted.
- **Upload size is not limited**, and files are held in memory.
