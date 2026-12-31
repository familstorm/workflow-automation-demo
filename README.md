# Workflow automation demo

[![ci](https://github.com/familstorm/workflow-automation-demo/actions/workflows/ci.yml/badge.svg)](https://github.com/familstorm/workflow-automation-demo/actions/workflows/ci.yml)

One trigger, two actions: a new form entry becomes a row in a spreadsheet file and a message in the team chat. It is written in Go with the standard library only.

It shows what I deliver when I automate a workflow: the source code, retries, an error log, and a guide. You accept the work when one good case and one failure case run in front of you.

## See both cases

You need Go 1.26 or later. The demo starts its own chat service, so there is no account to set up. All the data is invented.

```sh
git clone https://github.com/familstorm/workflow-automation-demo.git
cd workflow-automation-demo
go run ./cmd/demo
```

```text
1. Good case: the entry is stored and the message is sent
level=INFO msg=stored id=form-1
level=INFO msg="message sent" id=form-1
form service got 202 Accepted

2. Failure case: the chat service is down
level=INFO msg=stored id=form-2
level=WARN msg="message will be tried again" id=form-2 try=1 error="the chat service answered 503"
level=WARN msg="message will be tried again" id=form-2 try=2 error="the chat service answered 503"
level=ERROR msg="message failed" id=form-2 error="after 3 tries: the chat service answered 503"
form service got 202 Accepted

3. The chat service is back: send the failed message again
level=INFO msg="message sent" id=form-2
sent 1, still failing 0

entries.csv
form-1,Example Bakery,hello@bakery.example,Can you quote a website?
form-2,Sample Studio,team@studio.example,Our export stopped
```

## What it handles

- The chat service is down: two more tries, then the message is kept so you can send it later
- The form sends the same entry twice: it is stored and sent once
- Someone else calls the address: a request without the right signature is refused
- A name starts like a spreadsheet formula: it is stored as plain text

Each of these has a test. Run them with `go test ./...`.

## Use it

[docs/guide.md](docs/guide.md) covers the settings, what to do when something fails, and the limits.

## Contact

Hoa Pham, [familstorm.com](https://familstorm.com)

[MIT license](LICENSE)
