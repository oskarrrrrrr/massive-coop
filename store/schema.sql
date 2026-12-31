-- The times are in milliseconds since 1970.

CREATE TABLE games (
    id         INTEGER PRIMARY KEY,
    rules      TEXT NOT NULL,
    start      TEXT NOT NULL, -- the first position, as JSON
    started_at INTEGER NOT NULL,
    ended_at   INTEGER,       -- NULL if it's not finished, or never will be
    winner     INTEGER        -- the number of a team, -1 for a draw
);

CREATE TABLE turns (
    game       INTEGER NOT NULL REFERENCES games,
    number     INTEGER NOT NULL, -- from 1
    team       INTEGER NOT NULL,
    move       TEXT NOT NULL,
    chosen_by  TEXT NOT NULL,    -- votes, bot or chance
    outcome    TEXT NOT NULL,    -- JSON, depends on the game
    position   TEXT NOT NULL,    -- after the move, JSON
    scores     TEXT,             -- of all moves, JSON, NULL if the game doesn't know them
    online     INTEGER NOT NULL, -- players in the team
    votes      INTEGER NOT NULL,
    best_votes INTEGER NOT NULL, -- for one of the best moves
    best_move  INTEGER NOT NULL, -- 1 if the played move is one of the best
    ended_at   INTEGER NOT NULL,
    PRIMARY KEY (game, number)
) WITHOUT ROWID;

CREATE TABLE players (
    id         INTEGER PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE, -- from the cookie
    created_at INTEGER NOT NULL
);

CREATE TABLE votes (
    game   INTEGER NOT NULL,
    turn   INTEGER NOT NULL,
    player INTEGER NOT NULL REFERENCES players,
    move   TEXT NOT NULL,
    after  INTEGER NOT NULL, -- milliseconds from the start of the turn
    PRIMARY KEY (game, turn, player),
    FOREIGN KEY (game, turn) REFERENCES turns
) WITHOUT ROWID;

CREATE INDEX votes_of_player ON votes (player);
