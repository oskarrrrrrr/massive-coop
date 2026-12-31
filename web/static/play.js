// A game with the crowd or with the bot. How the board looks is in games/<rules>.js.

import { element, fill } from "./tools.js"

export class Play {
    // What the server has sent last, see core/room.go.
    state; you; tally
    deadline = 0 // of the phase, in the time of performance.now()

    socket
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
        this.clock = setInterval(() => this.showTime(), 100)
        this.comeBack = () => {
            // the phone was locked, or there was no network
            if (!document.hidden && !this.socket && !this.closed) this.connect()
        }
        document.addEventListener("visibilitychange", this.comeBack)
        addEventListener("online", this.comeBack)
    }

    close() {
        this.closed = true
        clearInterval(this.clock)
        clearTimeout(this.retry)
        document.removeEventListener("visibilitychange", this.comeBack)
        removeEventListener("online", this.comeBack)
        this.socket?.close()
        this.board?.close()
        document.title = TITLE
    }

    /* connection */

    connect() {
        clearTimeout(this.retry)
        const socket = new WebSocket(`${location.origin.replace("http", "ws")}/ws/${this.mode}`)
        this.socket = socket
        socket.onmessage = event => {
            if (this.socket === socket) this.receive(JSON.parse(event.data))
        }
        socket.onclose = () => {
            if (this.socket !== socket || this.closed) return
            this.socket = undefined
            this.show()
            // Everybody loses the connection when the server restarts, so they shouldn't
            // come back all at once.
            const delay = Math.min(500 * 2 ** this.retries++, 10_000)
            this.retry = setTimeout(() => this.connect(), delay * (0.5 + Math.random()))
        }
    }

    async receive(message) {
        this.retries = 0
        switch (message.type) {
        case "you":
            if (this.you && this.you.team !== message.team) this.teamChanged = true
            this.you = message
            break
        case "tally":
            this.tally = message
            break
        case "state":
            if (this.tally?.turn !== message.turn || this.state?.game !== message.game) {
                this.tally = this.tally && { ...this.tally, voted: 0, votes: null }
            }
            this.state = message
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
        this.socket.send(JSON.stringify({ turn: this.state.turn, move }))
        this.you.vote = move // the server confirms it with the same
        this.you.turn = this.state.turn
        this.show()
    }

    myVote() {
        return this.you.turn === this.state.turn && this.state.phase === "voting" ? this.you.vote : ""
    }

    isMyTurn() { return this.state.phase === "voting" && this.state.team === this.you.team }
    canVote() { return this.socket?.readyState === WebSocket.OPEN && this.isMyTurn() && !this.myVote() }

    /* what's on the page */

    show() {
        const { state, you, tally, board } = this
        if (!state || !you || !board) {
            if (!this.socket && this.retries > 1) this.headline.textContent = "Can't connect, trying again…"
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
        if (this.socket && isVoting) seconds = `${Math.ceil(left / 1000)} s`
        if (this.socket && state.phase === "over") seconds = `next game in ${Math.ceil(left / 1000)} s`
        this.seconds.textContent = seconds
        this.timer.classList.toggle("none", !this.socket || !isVoting)
        this.timer.classList.toggle("yours", this.canVote())
        this.timer.style.setProperty("--color", `var(--team-${state.team})`)
        this.timer.firstElementChild.style.transform = `scaleX(${Math.min(1, left / state.msTotal || 0)})`
    }

    describe(state, time) {
        if (!this.socket) return "Connection lost, trying again…"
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
            if (state.last.by === "chance") return `Nobody in ${team} voted, so it's random…`
            if (state.last.by === "bot") return `The bot picked for ${team}…`
            return isSolo ? "You picked…" : `Team ${team} picked…`
        }
        case "over":
            if (state.winner < 0) return "It's a draw"
            return state.winner === this.you.team ? "You win!" : "You lose"
        }
        return ""
    }
}

const TITLE = document.title
