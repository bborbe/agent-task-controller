# Agent Task Controller

[![CI](https://github.com/bborbe/agent-task-controller/actions/workflows/ci.yml/badge.svg)](https://github.com/bborbe/agent-task-controller/actions/workflows/ci.yml)

Connects the tasks in an Obsidian vault with the AI agents that work on them. Each task is a Markdown file; this service turns task changes into Kafka events and writes the agents' results back into the task.

## How it works

```
Obsidian vault  <->  vault-api  <->  agent-task-controller  <->  Kafka  <->  agent-task-executor  ->  Kubernetes Job
```

- **Vault to Kafka:** it scans the task folder, finds tasks that were changed or deleted, and publishes an event for each one.
- **Kafka to vault:** it consumes commands that create a task, update its fields, record a result or complete it, and applies them to the task file.

The controller has no Git clone and no Kubernetes access. It reads and writes tasks through [vault-api](https://github.com/bborbe/vault-api), which saves them through [git-rest](https://github.com/bborbe/git-rest). One controller serves one vault.

## Related repositories

| Repository | Role |
|---|---|
| [agent](https://github.com/bborbe/agent) | Shared Go types and schemas for tasks and agents |
| [agent-task-executor](https://github.com/bborbe/agent-task-executor) | Starts a Kubernetes Job for a task assigned to an agent |
| [vault-api](https://github.com/bborbe/vault-api) | Typed REST API over the vault |
| [vault-ui](https://github.com/bborbe/vault-ui) | Kanban board for people |

## Configuration

Every option is a flag and an environment variable. The required ones:

| Variable | Description |
|---|---|
| `VAULT_NAME` | Name of the vault this controller serves |
| `TASK_DIR` | Task folder inside the vault, for example `24 Tasks` |
| `VAULT_API_URL` | vault-api base URL |
| `KAFKA_BROKERS` | Comma-separated Kafka brokers |
| `BRANCH` | Kafka topic prefix branch |
| `DATA_DIR` | Folder for the BoltDB store; it must survive a restart |
| `AUTO_INJECT_TASK_IDENTIFIER` | Add missing task identifiers; `true` on exactly one replica per vault |
| `LISTEN` | HTTP listen address |
| `SENTRY_DSN` | Sentry DSN for error reporting |

See `main.go` for the optional ones, such as the scan interval and the retry settings.

## HTTP endpoints

| Endpoint | Description |
|---|---|
| `/healthz` | Liveness check |
| `/readiness` | Ready when vault-api answers |
| `/metrics` | Prometheus metrics |
| `/trigger` | Scan the vault now |
| `/setloglevel/{level}` | Change the log level for five minutes |

## Development

```bash
make test       # run the tests
make precommit  # run all checks
```

This repository publishes the image `docker.io/bborbe/agent-task-controller`. Deployment configuration lives elsewhere.

## Documentation

- [Controller design](docs/controller-design.md): change detection, command processing and merge rules
- [Task service design](docs/task-service-design.md)
- [Job creator design](docs/job-creator-design.md)
- [Period token semantics](docs/period-token-semantics.md)

## License

BSD-style license. See the [LICENSE](LICENSE) file for details.
