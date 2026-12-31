// A game with the crowd or with the bot. How the board looks is in games/<rules>.js.

import { element, fill } from "./tools.js"

export class Play {
    // What the server has sent last, see core/room.go.
    state; you; tally
    deadline = 0 // of the phase, in the time of performance.now()

    socket
    isConnected = false // something has come from the socket
    heardAt = 0 // when it was, or when it started to connect
    votedAt // when the vote was sent, if the server hasn't confirmed it yet
    refusal = "" // why the server doesn't want to talk
    retries = 0
    closed = false

    constructor(root, mode) {
        this.mode = mode
        root.replaceChildren(document.getElementById("play").content.cloneNode(true))
        this.team = root.querySelector(".team")
        this.headline = root.querySelector(".headline")
        this.seconds = root.querySelector(".seconds")
        this.timer = root.querySelector(".timer")
        this.crowd = root.querySelector(".crowd")
        this.root = root.querySelector(".board")
        this.connect()
        this.clock = setInterval(() => {
            this.checkConnection()
            this.showTime()
        }, 100)
        this.comeBack = () => {
            // The phone was locked, or there was no network, and the old connection may
            // only look like it works.
            if (document.hidden) return
            if (!this.socket || performance.now() - this.heardAt > PING_TIME * 1.2) this.connect()
        }
        document.addEventListener("visibilitychange", this.comeBack)
        addEventListener("online", this.comeBack)
        this.wakeUp = () => {
            if (!this.you?.away || !this.isConnected || document.hidden) return
            this.you.away = false
            this.send(0, "") // it isn't a vote, but it's a sign that somebody is here
        }
        for (const event of SIGNS_OF_LIFE) addEventListener(event, this.wakeUp)
    }

    close() {
        this.closed = true
        clearInterval(this.clock)
        clearTimeout(this.retry)
        document.removeEventListener("visibilitychange", this.comeBack)
        removeEventListener("online", this.comeBack)
        for (const event of SIGNS_OF_LIFE) removeEventListener(event, this.wakeUp)
        this.disconnect()
        this.board?.close()
        document.title = TITLE
    }

    /* connection */

    connect() {
        this.disconnect()
        this.heardAt = performance.now()
        const socket = new WebSocket(`${location.origin.replace("http", "ws")}/ws/${this.mode}`)
        this.socket = socket
        socket.onmessage = event => {
            if (this.socket === socket) this.receive(JSON.parse(event.data))
        }
        socket.onclose = event => {
            if (this.socket !== socket) return
            this.refusal = event.reason
            this.reconnect()
        }
    }

    disconnect() {
        clearTimeout(this.retry)
        const socket = this.socket
        this.socket = this.votedAt = undefined // before closing, so it's clear that it's on purpose
        this.isConnected = false
        socket?.close()
    }

    reconnect() {
        this.disconnect()
        this.show()
        // Everybody loses the connection when the server restarts, so they shouldn't come
        // back all at once.
        const delay = Math.min(500 * 2 ** this.retries++, 10_000)
        this.retry = setTimeout(() => this.connect(), delay * (0.5 + Math.random()))
    }

    // When the network changes, the browser can think for a long time that everything is fine.
    checkConnection() {
        if (!this.socket) return
        const now = performance.now()
        const limit = this.isConnected ? PING_TIME * 2.5 : ANSWER_TIME * 2
        if (now - this.heardAt > limit || now - this.votedAt > ANSWER_TIME) this.reconnect()
    }

    send(turn, move) {
        this.socket.send(JSON.stringify({ turn, move }))
    }

    async receive(message) {
        this.heardAt = performance.now()
        if (message.type === "alive") return
        this.isConnected = true
        this.retries = 0
        this.refusal = ""
        switch (message.type) {
        case "you":
            if (this.you && this.you.team !== message.team) this.teamChanged = true
            this.you = message
            this.votedAt = undefined
            if (message.turn === 0) return // the state of the new game comes right after it
            break
        case "tally":
            this.tally = message
            break
        case "state":
            if (this.tally?.turn !== message.turn || this.state?.game !== message.game) {
                this.tally = this.tally && { ...this.tally, voted: 0, votes: null }
            }
            this.state = message
            this.votedAt = undefined // it's too late to confirm it when the turn is over
            this.deadline = performance.now() + message.msLeft
            if (!this.game) {
                this.game = await import(`./games/${message.rules}.js`)
                if (this.closed) return
                this.board ??= new this.game.Board(this.root, move => this.vote(move))
            }
            break
        }
        this.show()
    }

    vote(move) {
        if (!this.canVote() || !this.state.moves.includes(move)) return
        this.send(this.state.turn, move)
        this.votedAt = performance.now()
        this.you.vote = move // the server confirms it with the same
        this.you.turn = this.state.turn
        this.show()
    }

    myVote() {
        return this.you.turn === this.state.turn && this.state.phase === "voting" ? this.you.vote : ""
    }

    isMyTurn() { return this.state.phase === "voting" && this.state.team === this.you.team }
    canVote() { return this.isConnected && this.isMyTurn() && !this.myVote() }

    /* what's on the page */

    show() {
        const { state, you, tally, board } = this
        if (!state || !you || !board) {
            if (this.retries > 1) this.headline.textContent = this.refusal || CONNECTION_LOST
            return
        }
        const revealing = state.phase === "reveal"
        board.show({
            position: state.position,
            team: state.team,
            last: state.last,
            // the time is counted from the moment when the last move was made
            time: revealing ? state.msTotal - (this.deadline - performance.now()) : Infinity,
            length: revealing ? state.msTotal : 0,
            votes: this.mode === "solo" ? null : state.phase === "voting" ? tally?.votes : revealing ? state.last.votes : null,
            myVote: this.myVote(),
            canVote: this.canVote(),
        })

        this.team.hidden = false
        this.team.style.setProperty("--color", `var(--team-${you.team})`)
        fill(this.team, element("span", { class: "dot" }), `You're ${state.teams[you.team]}`)
        if (this.teamChanged) {
            this.teamChanged = false
            this.team.classList.remove("changed")
            void this.team.offsetWidth // starts the animation again
            this.team.classList.add("changed")
        }
        this.showCrowd()
        this.showTime()
        document.title = this.canVote() && this.mode === "crowd" ? `Your turn! · ${TITLE}` : TITLE
    }

    showCrowd() {
        const { state, tally } = this
        if (this.mode === "solo" || !tally) {
            this.crowd.replaceChildren()
            return
        }
        const online = tally.online.map((count, team) => {
            const color = element("span", { class: "dot" })
            color.style.setProperty("--color", `var(--team-${team})`)
            return element("span", { class: "online" }, color, ` ${state.teams[team]} `, element("b", {}, count.toLocaleString()))
        })
        const voted = element("span", {})
        if (state.phase === "voting" && tally.online[state.team] > 0) {
            voted.append(element("b", {}, tally.voted.toLocaleString()), ` of ${tally.online[state.team].toLocaleString()} voted`)
        }
        fill(this.crowd, element("span", {}, ...online, "online"), voted)
    }

    // Everything that changes when nothing comes from the server.
    showTime() {
        const { state } = this
        if (!state || !this.you || !this.board) return
        const left = Math.max(0, this.deadline - performance.now())
        const headline = this.describe(state, state.msTotal - left)
        if (this.headline.textContent !== headline) this.headline.textContent = headline

        const isVoting = state.phase === "voting" && this.mode === "crowd"
        let seconds = ""
        if (this.isConnected && isVoting) seconds = `${Math.ceil(left / 1000)} s`
        if (this.isConnected && state.phase === "over") seconds = `next game in ${Math.ceil(left / 1000)} s`
        this.seconds.textContent = seconds
        this.timer.classList.toggle("none", !this.isConnected || !isVoting)
        this.timer.classList.toggle("yours", this.canVote())
        this.timer.style.setProperty("--color", `var(--team-${state.team})`)
        this.timer.firstElementChild.style.transform = `scaleX(${Math.min(1, left / state.msTotal || 0)})`
    }

    describe(state, time) {
        if (!this.isConnected) return this.refusal || CONNECTION_LOST
        const isSolo = this.mode === "solo"
        switch (state.phase) {
        case "voting":
            if (this.isMyTurn()) {
                if (!this.myVote()) return isSolo ? "Your turn" : "Your turn, vote!"
                return isSolo ? "Here it goes…" : "You voted"
            }
            if (isSolo || this.tally?.online[state.team] === 0) return `The bot plays for ${state.teams[state.team]}…`
            return `Team ${state.teams[state.team]} is voting`
        case "reveal": {
            const team = state.teams[state.last.team]
            if (time >= this.game.outcomeTime(state.msTotal)) return this.game.describe(state.last, state.teams)
            const move = this.game.moveName(state.last.move)
            if (state.last.by === "chance") return "No votes, so a random move…"
            if (state.last.by === "bot") return `The bot picked ${move} for ${team}…`
            return `${isSolo ? "You" : `Team ${team}`} picked ${move}…`
        }
        case "waiting":
            return "Paused, nobody was here"
        case "over":
            if (state.winner < 0) return "It's a draw"
            return state.winner === this.you.team ? "You win!" : "You lose"
        }
        return ""
    }
}

const TITLE = document.title
const CONNECTION_LOST = "No connection, trying again…"
const PING_TIME = 10_000 // how often anything comes from the server, see web/socket.go
const ANSWER_TIME = 5_000 // for the server to confirm a vote
const SIGNS_OF_LIFE = ["pointermove", "pointerdown", "keydown", "visibilitychange"]
