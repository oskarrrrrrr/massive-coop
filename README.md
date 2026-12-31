# Massive Co-op

Two crowds play probabilistic tic-tac-toe against each other. When it's the turn of your
team, everybody in it votes, and the most popular square is picked. Then a die with 20
sides decides what lands there: your mark, nothing, or the mark of the other team. Every
square has its own odds. The idea of the game comes from
[Cameron Sun](https://www.csun.io/2024/06/08/probabilistic-tic-tac-toe.html).

You can also play alone against a bot, look at the statistics and watch the old games.

The first version, with ordinary tic-tac-toe, is on the branch `main`.

## Running

    go run .

Then open <http://localhost:8080>. A player is remembered by a cookie, so to play against
yourself open another window in the private mode. All the options are in `go run . -help`,
for example `-turn 5s` makes the turns shorter. With `-static web/static` changes of the
page are visible after a refresh.

    go test -race ./...

## How it works

- `core` runs a game of a crowd: teams, votes, time and the bot. It doesn't know what game
  it is. One goroutine owns everything in a room, others only send it requests. A solo game
  is a room too, with one player and no time limit.
- `tictactoe` has the rules, and it knows the best moves (`solve.go`).
- `store` keeps every game, turn and vote in SQLite, and counts the statistics.
- `web` connects browsers with rooms by websockets. The page in `web/static` has no build
  step. The server decides everything, also what the die shows. Votes of others aren't even
  sent to a player who can still vote.

The number of messages is what limits the number of players, because everybody has to know
how everybody votes. So the votes are summed up and sent at most twice a second.

Somebody who misses two turns of the team is away until they touch the page: nobody waits
for them, and the game stops when everybody is away.

There are no accounts, so with a private window you can be in both teams, or vote a few
times. The limits for one address only make it harder to do it on a big scale.

## Another game

It needs two things, `Rules` changed in `main.go`, and another title, description and icon in
`web/static/index.html`. For more than two teams also their colors in `style.css`, like
`--team-0`.

1. A type with the methods of `core.Rules`, and one with those of `core.Position`. Moves are
   strings in any notation, so it can be `e2e4`. If a position has also the method of
   `core.Advisor`, the bot plays well and there are statistics about the best moves.
2. `web/static/games/<name of the rules>.js` which draws it and exports:
   - `Board`, a class with `constructor(element, onMove)`, `show(view)` and `close()`. What's
     in the view is described in the one for tic-tac-toe.
   - `outcomeTime(length)`: after how much of the time for showing a move its outcome is known
   - `describe(last, teams)`: what the last move did
   - `moveName(move)`, `thumbnail(position)` and `kinds` for the history
   - `explain()`: elements with the rules, and `GAME` in `app.js` is the name of the file

## Putting it online

It's one file, with the page inside, and another one with the database.

    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o massive-coop .

`/etc/systemd/system/massive-coop.service`:

    [Service]
    ExecStart=/usr/local/bin/massive-coop -address localhost:8080 -db /var/lib/massive-coop/games.db
    DynamicUser=yes
    StateDirectory=massive-coop
    LimitNOFILE=65536
    Restart=always

    [Install]
    WantedBy=multi-user.target

`Caddyfile`:

    example.com {
        encode
        reverse_proxy localhost:8080
    }

- A restart ends the game that is being played, and the players connect again by themselves.
- One address can have 50 connections and open one new per second (`-max-per-ip`). The
  address is the last one in `X-Forwarded-For`, which Caddy and nginx (with
  `$proxy_add_x_forwarded_for`) add. If there's another proxy in front of Caddy, like
  Cloudflare, that would be the address of the proxy, the same for many players. Then Caddy
  has to know the addresses of the proxy, and send the one of the player:

      {
          servers {
              trusted_proxies static 173.245.48.0/20 103.21.244.0/22 # and the rest of them
              trusted_proxies_strict # without it the players can make up their addresses
          }
      }
      example.com {
          encode
          reverse_proxy localhost:8080 {
              header_up X-Forwarded-For {client_ip}
          }
      }

- To copy the database when it's running: `sqlite3 games.db ".backup copy.db"`

To see how many players a machine can take, start it with `-max-per-ip 0` and run
`go run ./cmd/loadtest -players 5000`, best from another one.
