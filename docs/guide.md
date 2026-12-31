# Guide

## What runs

1. The form service sends each new entry to `POST /form` as JSON, with a signature.
2. The server checks the signature and the fields, and adds a row to `data/entries.csv`.
3. It posts a message to the chat tool.

## Start it

| Setting | Meaning |
|---|---|
| `CHAT_WEBHOOK_URL` | Incoming webhook of your chat tool. It must accept JSON like `{"text": "..."}`. Treat it as a password |
| `FORM_SECRET` | A long random text that only you and the form service know |

```sh
go run ./cmd/server
```

The form service puts the HMAC-SHA256 of the request body, in hex, in the `X-Signature` header.

## When something fails

| Case | What happens | What you do |
|---|---|---|
| Chat is slow, limits you (429) or has an error (5xx) | Two more tries, after 1 and 4 seconds | Nothing |
| Chat still fails, or refuses the message (other 4xx) | The row is stored, and the entry goes to `data/failed.jsonl` | Fix the cause, stop the server, run `go run ./cmd/server -replay`, start it again |
| The same entry arrives twice | It is stored and sent once | Nothing |
| Wrong signature or a missing field | Refused, nothing is stored | Check the form settings |
| The file cannot be written | The form service gets a 500 | Free the disk or fix the permissions, then send the entry again |

The log goes to the terminal as JSON, one line for each event, with the entry ID. It does not hold the chat address, names or messages.

## Limits

- One server at a time: it is the only writer of the two files.
- Entries are handled one after the other. While the chat service is down, each entry can take several seconds.
- If the server stops between the row and the message, that message is not sent and is not in `failed.jsonl`.
