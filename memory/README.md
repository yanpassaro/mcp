# Memory MCP

Memória persistente em **SQLite** para o agente guardar fatos, preferências, decisões e contexto entre sessões. Busca full-text (FTS5) com ranking.

## Tools

| Tool | O que faz |
| --- | --- |
| `memory_save` | Salva uma memória. `content` é obrigatório; `title` e `tags` são opcionais. Retorna o id. |
| `memory_search` | Busca full-text e ranqueia (`bm25`). `query` vazia lista as mais recentes. `tags` filtra (todas as tags). |
| `memory_list` | Lista as memórias mais recentes, opcionalmente filtradas por `tags`. |
| `memory_forget` | Remove uma memória pelo `id`. |

```json
{ "content": "O deploy usa task build e o binário sai em dist/", "title": "deploy", "tags": ["projeto", "build"] }
```

```json
{ "query": "deploy", "tags": ["projeto"], "limit": 10 }
```

```json
{ "id": 12 }
```

## Variáveis de ambiente

| Variável | Padrão | Descrição |
| --- | --- | --- |
| `MEMORY_STATE_DIR` | `~/.local/state/memory` | pasta do banco (`memory.db`) |

## Notas

- Busca usa **FTS5** com `bm25`; se o build do SQLite não tiver FTS5, cai para `LIKE`.
- `tags` são normalizadas (minúsculas, sem espaços) e combinadas com **AND**.
- `created_at`/`updated_at` em UTC (RFC 3339).
