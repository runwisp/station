# Log search

The search box in the top bar searches the logs of every run in the
organization at once. `/` or Ctrl+K (⌘K on a Mac) jumps to it. On a task's or
runner's pages the search starts limited to that task or runner. The URL holds
the query and the filters, so a search can be shared and reloaded.

## Writing a query

- Words are runs of letters or digits. Everything else separates them,
  including `_ - . / :`.
- A query is one or more terms, separated by spaces. A line matches when it
  contains every term, in any order.
- Terms match whole words: `timeout` finds `timeout` and `request-timeout`,
  but not `timeouts`.
- `*` matches any characters on the same line, spaces included, or none.
  A term with a `*` in it also matches when its end runs on into a longer
  word: `Gate*Cli` finds `GatewayClient`.
- `"..."` makes one term that keeps its spaces.
- `\` escapes `*`, `"` and `\`.
- A query needs at least one word of 3 or more letters or digits. It can
  have at most 8 terms and 256 bytes.

| Query | Finds |
| --- | --- |
| `*Exception` | `RuntimeException`, `IOException`, `ExceptionHandler` |
| `Gate*Cli` | `GatewayClient`, `GateCli`, but not `NoGatewayClient` |
| `status*error` | `status: 500 internal error`, `status=errors` |
| `ErrorException` | that word only |
| `3f2b8c1e-9d4a-4f6b-8e2a-7c5d1b0a9e34` | that UUID, as a whole |
| `a1b2c3d*` | a short git hash, and the full hashes that start with it |
| `"connection refused"` | the two words together |
| `disk full` | lines with both words, in any order |

When a search finds nothing, it tries again with a `*` at both ends of
every term and says so: `cepti` found nothing, so it shows the matches for
`*cepti*` instead.

## Where it searches

The search has two sources, and their results land in one list:

1. Every connected runner searches the logs its daemon keeps on its machine.
   These include runs set to **Keep on runner** and runs still going. A
   runner that's offline, has a daemon too old to search or runs out of time
   says so on its chip; a run whose log was uploaded can still turn up under
   stored logs.
2. Stored logs, the ones uploaded to the station, are searched on the station.

## When stored logs aren't searched

If search of stored logs isn't enabled for the organization, the page says
so in place of the stored logs chip. Runner results come in as usual. To
search the stored log of one run, use **Find in log** on the run page (see
[Runs and logs](runs.md#reading-logs)).

## Limits

Stored logs are searched 20 runs at a time, newest first; the next runs load
as you scroll to the end of the list.

The runners' logs are searched in full at once, up to 500 matching lines.
Past that, the page says it's showing the first results; narrow the search
by task, runner, time range or more terms to see the rest.

Leaving the page, or starting another search, stops the one running on
every runner.
