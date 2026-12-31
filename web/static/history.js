// Statistics, the last games, and any of them played again.

import { element } from "./tools.js"

const load = async path => {
    const response = await fetch(path)
    if (!response.ok) throw new Error(`${path}: ${response.status}`)
    return response.json()
}

const percent = (part, whole) => whole > 0 ? `${Math.round(part / whole * 100)}%` : "–"
const number = value => value.toLocaleString(undefined, value < 100_000 ? {} : { notation: "compact", maximumFractionDigits: 1 })
const plural = (count, name) => `${number(count)} ${name}${count === 1 ? "" : "s"}`

export class History {
    constructor(root) {
        root.replaceChildren(document.getElementById("history").content.cloneNode(true))
        this.root = root
        this.load().catch(error => {
            console.error(error)
            if (!this.closed) root.replaceChildren(element("p", { class: "empty" }, "The history can't be loaded now, try again later."))
        })
    }

    close() { this.closed = true }

    async load() {
        const [stats, last, you] = await Promise.all(["/api/stats", "/api/games", "/api/me"].map(load))
        const game = await import(`./games/${last.rules}.js`)
        if (this.closed) return
        const [tiles, yours] = this.root.querySelectorAll(".tiles")

        tiles.append(
            tile(number(stats.games), stats.games === 1 ? "game" : "games"),
            tile(number(stats.votes), stats.votes === 1 ? "vote" : "votes"),
            tile(number(stats.players), stats.players === 1 ? "player" : "players"),
        )
        if (stats.turns > 0) {
            this.root.querySelector(".charts").append(...[
                stats.games > 0 && winsChart(stats),
                stats.scoredTurns > 0 && wisdomChart(stats),
                stats.luck.length > 0 && luckChart(stats, game.kinds),
            ].filter(Boolean))
        }

        if (you.votes > 0) {
            yours.append(tile(number(you.votes), you.votes === 1 ? "vote" : "votes"), tile(percent(you.withCrowd, you.votes), "with the crowd"))
            if (you.games > 0) yours.append(tile(`${number(you.wins)} of ${number(you.games)}`, "games won"))
            if (you.scoredVotes > 0) yours.append(tile(percent(you.bestVotes, you.scoredVotes), "for the best move"))
        } else {
            yours.replaceWith(nothing("You haven't voted yet. "))
        }

        const games = this.root.querySelector(".games")
        if (last.games.length === 0) games.replaceWith(nothing("No game has ended yet. "))
        for (const { id, winner, turns, players, position } of last.games) {
            games.append(element("a", { href: `#game-${id}` },
                game.thumbnail(position),
                element("b", {}, winner < 0 ? "Draw" : `${last.teams[winner]} won`),
                `${plural(turns, "turn")}, ${plural(players, "player")}`,
            ))
        }
    }
}

const nothing = text => element("p", { class: "empty" }, text, element("a", { href: "#crowd" }, "Play with the crowd"))
const tile = (value, name) => element("div", { class: "tile" }, element("b", {}, value), element("span", {}, name))

function colored(name, attributes, color) {
    const result = element(name, attributes)
    result.style.setProperty("--color", color)
    return result
}

function winsChart({ games, wins, draws, teams }) {
    const parts = wins.map((count, team) => [teams[team], count, `var(--team-${team})`])
    parts.push(["draw", draws, "var(--meh)"])
    const bar = element("div", { class: "parts" })
    const legend = element("div", { class: "legend" })
    for (const [name, count, color] of parts) {
        const text = `${number(count)} (${percent(count, games)})`
        if (count > 0) {
            const part = colored("div", { title: `${name}: ${text}` }, color)
            part.style.flexGrow = count
            bar.append(part)
        }
        legend.append(element("span", {}, colored("span", { class: "dot" }, color), element("b", {}, name), ` ${text}`))
    }
    return element("div", { class: "chart wide" }, element("h3", {}, "Who wins"), bar, legend)
}

function wisdomChart({ scoredTurns, bestTurns, scoredVotes, bestVotes }) {
    return element("div", { class: "chart" },
        element("h3", {}, "Is the crowd wise?"),
        element("p", {}, "How often the best move is picked"),
        bars([
            ["by the crowd", bestTurns / scoredTurns, "var(--team-0)"],
            ["by one voter", bestVotes / scoredVotes, "var(--muted)"],
        ].map(([name, part, color]) => ({ name, part, color, text: percent(part, 1) }))),
    )
}

function luckChart({ luck }, kinds) {
    const count = luck.reduce((sum, { count }) => sum + count, 0)
    const order = Object.keys(kinds)
    luck.sort((a, b) => order.indexOf(a.kind) - order.indexOf(b.kind))
    return element("div", { class: "chart" },
        element("h3", {}, "Is luck fair?"),
        element("p", {}, "How often it happened, and the line is how often it should"),
        bars(luck.map(({ kind, count: times, expected }) => ({
            name: kinds[kind].name, color: kinds[kind].color, part: times / count, expected: expected / count,
            text: percent(times, count), title: `${number(times)} times, ${number(Math.round(expected))} expected`,
        }))),
    )
}

// The parts are from 0 to 1.
function bars(rows) {
    const chart = element("div", { class: "bars" })
    for (const { name, part, expected, color, text, title } of rows) {
        const fill = colored("div", {}, color)
        fill.style.width = `${part * 100}%`
        const bar = element("div", { class: "bar", title: title ?? `${name}: ${text}` }, fill)
        if (expected !== undefined) {
            const line = element("i", {})
            line.style.left = `${expected * 100}%`
            bar.append(line)
        }
        chart.append(element("span", {}, name), bar, element("span", { class: "number" }, text))
    }
    return chart
}

/* playing a game again */

const TURN_TIME = 3000

export class Replay {
    turn = 0 // how many have been made

    constructor(root, id) {
        root.replaceChildren(document.getElementById("replay").content.cloneNode(true))
        this.headline = root.querySelector(".headline")
        this.details = root.querySelector(".details")
        this.root = root.querySelector(".board")
        this.buttons = Object.fromEntries([...root.querySelectorAll("[data-step]")].map(button => [button.dataset.step, button]))
        for (const button of Object.values(this.buttons)) button.disabled = true
        this.load(id).catch(error => {
            console.error(error)
            this.headline.textContent = "There's no such game, or it hasn't ended yet."
        })
    }

    close() {
        this.closed = true
        clearTimeout(this.timer)
        clearTimeout(this.describing)
        this.board?.close()
    }

    async load(id) {
        const [replay, last] = await Promise.all([load(`/api/games/${id}`), load("/api/games")])
        this.game = await import(`./games/${last.rules}.js`)
        if (this.closed) return
        this.replay = replay
        this.teams = last.teams
        this.board = new this.game.Board(this.root, () => {})
        const steps = {
            first: () => this.goTo(0),
            back: () => this.goTo(this.turn - 1),
            next: () => this.goTo(this.turn + 1, true),
            last: () => this.goTo(replay.turns.length),
        }
        for (const [name, step] of Object.entries(steps)) {
            this.buttons[name].onclick = () => {
                this.stop()
                step()
            }
        }
        this.buttons.play.disabled = false
        this.buttons.play.onclick = () => this.timer ? this.stop() : this.play()
        this.goTo(0)
    }

    play() {
        if (this.turn === this.replay.turns.length) this.goTo(0)
        const next = () => {
            if (this.turn === this.replay.turns.length) return this.stop()
            this.goTo(this.turn + 1, true)
            this.timer = setTimeout(next, TURN_TIME * 1.35)
        }
        next()
        this.buttons.play.textContent = "Pause"
    }

    stop() {
        clearTimeout(this.timer)
        this.timer = undefined
        this.buttons.play.textContent = "Play"
    }

    goTo(turn, withRoll = false) {
        const { turns, start, winner } = this.replay
        this.turn = turn
        const last = turns[turn - 1] ?? null
        this.board.show({
            position: last?.position ?? start,
            team: turns[turn]?.team ?? 0,
            last,
            time: withRoll ? 0 : Infinity,
            length: withRoll ? TURN_TIME : 0,
            votes: withRoll ? last.votes : null,
            myVote: "",
            canVote: false,
        })
        this.buttons.first.disabled = this.buttons.back.disabled = turn === 0
        this.buttons.next.disabled = this.buttons.last.disabled = turn === turns.length

        clearTimeout(this.describing)
        const isEnd = turn === turns.length
        const result = winner < 0 ? "It's a draw" : `${this.teams[winner]} won`
        const outcome = !last ? `Game ${this.replay.id}` : this.game.describe(last, this.teams) + (isEnd ? ` ${result}.` : "")
        this.headline.textContent = withRoll ? `Turn ${turn} of ${turns.length}…` : outcome
        if (withRoll) this.describing = setTimeout(() => { this.headline.textContent = outcome }, this.game.outcomeTime(TURN_TIME))
        this.details.replaceChildren(...last ? this.describeMove(last) : [plural(turns.length, "turn"), ". ", result, "."])
    }

    describeMove({ team, move, by, votes, scores }) {
        const { moveName } = this.game
        const count = Object.values(votes).reduce((sum, count) => sum + count, 0)
        const text = [`${this.teams[team]} picked `, element("b", {}, moveName(move)), {
            votes: ` with ${number(votes[move] ?? 0)} of ${plural(count, "vote")}.`,
            bot: ", it was the bot.",
            chance: " by chance, because nobody voted.",
        }[by]]
        if (scores) {
            const best = Object.keys(scores).reduce((a, b) => scores[b] > scores[a] + 1e-6 ? b : a)
            const isBest = scores[move] >= scores[best] - 1e-6
            text.push(...isBest
                ? [` It was the best move, worth ${percent(scores[move], 1)} of a win.`]
                : [" The best move was ", element("b", {}, moveName(best)), `, worth ${percent(scores[best], 1)} of a win and not ${percent(scores[move], 1)}.`])
        }
        return text
    }
}
