// Draws the game from tictactoe/position.go. What every game has to export is described
// in README.md.

import { element } from "../tools.js"
import { Die, makeRandom } from "./die.js"

// Parts of the time for showing the result. How long all of it is depends on the server,
// see -reveal in main.go.
const THROW = 0.05, STOP = 0.62, LAND = 0.74, LANDED = 0.84

export const outcomeTime = length => length * STOP

export const kinds = {
    good: { name: "Good", color: "var(--good)" },
    meh: { name: "Nothing", color: "var(--meh)" },
    bad: { name: "Bad", color: "var(--bad)" },
}

const PLACES = [
    "the top left", "the top", "the top right", "the left", "the center", "the right",
    "the bottom left", "the bottom", "the bottom right",
]
export const moveName = move => PLACES[move]

export function describe(last, teams) {
    switch (last.outcome.kind) {
    case "good": return `It worked, ${teams[last.team]} gets ${moveName(last.move)}!`
    case "bad": return `It backfired, ${teams[1 - last.team]} gets ${moveName(last.move)}!`
    }
    return "Nothing happens"
}

const sum = numbers => numbers.reduce((a, b) => a + b, 0)
const hash = text => [...text].reduce((hash, char) => Math.imul(hash, 31) + char.charCodeAt() | 0, 7)
const clamp = x => Math.max(0, Math.min(1, x))
const calm = matchMedia("(prefers-reduced-motion: reduce)")
const dark = matchMedia("(prefers-color-scheme: dark)")

const MARGIN = 0.1 // around the board, for the die that comes from the outside

export class Board {
    view
    startedAt = 0 // the moment of the last move, in the time of performance.now()
    levels = Array(9).fill(0) // how much of each square is filled with votes
    hovered = -1

    constructor(root, onMove) {
        this.root = root
        this.canvas = element("canvas", { "aria-hidden": "true" })
        Object.assign(this.canvas.style, {
            position: "absolute", inset: `${-MARGIN * 100}%`, width: `${100 + 200 * MARGIN}%`, height: `${100 + 200 * MARGIN}%`,
            pointerEvents: "none",
        })
        // They can't be seen, but they do everything that buttons can do.
        const grid = element("div", {})
        Object.assign(grid.style, {
            position: "absolute", inset: 0, display: "grid", gap: `${GAP * 100}%`, grid: "1fr 1fr 1fr / 1fr 1fr 1fr",
        })
        this.squares = PLACES.map((_, i) => {
            const square = element("button", { type: "button" })
            Object.assign(square.style, { background: "none", boxShadow: "none", padding: 0, minHeight: 0, transform: "none", borderRadius: "12%" })
            square.onclick = () => { if (this.isFree(i) && this.view.canVote) onMove(String(i)) }
            square.onpointerenter = event => { if (event.pointerType === "mouse") this.hover(i) }
            square.onpointerleave = () => this.hover(-1)
            return square
        })
        grid.append(...this.squares)
        root.replaceChildren(this.canvas, grid)

        this.redraw = () => this.draw()
        this.recolor = () => { this.colors = readColors(root); this.draw() }
        this.recolor()
        dark.addEventListener("change", this.recolor)
        this.resizing = new ResizeObserver(this.redraw)
        this.resizing.observe(root)
    }

    close() {
        this.closed = true
        dark.removeEventListener("change", this.recolor)
        this.resizing.disconnect()
    }

    // The view has:
    //   position, team     who moves now
    //   last               the last move with its outcome and votes, or null
    //   time, length       since the last move was made, and for how long it's shown
    //   votes              by moves, null when they are a secret
    //   myVote, canVote
    show(view) {
        this.view = view
        this.startedAt = performance.now() - view.time
        if (view.length === 0) {
            if (this.roll) this.levels.fill(0) // the votes of the next turn have nothing to do with it
            this.roll = undefined
        } else {
            // everybody should see the same roll
            const roll = JSON.stringify([view.last.team, view.last.move, view.last.outcome, view.position.cells])
            if (this.roll !== roll) this.die = makeDie(view.last, makeRandom(hash(roll)))
            this.roll = roll
        }
        for (const [i, square] of this.squares.entries()) {
            const { good, meh, bad } = view.position.odds[i]
            const canClick = view.canVote && this.isFree(i)
            const label = [this.isFree(i) ? `${good}% good, ${meh}% nothing, ${bad}% bad` : view.position.cells[i]]
            if (view.votes?.[i]) label.push(`${view.votes[i]} votes`)
            if (view.myVote === String(i)) label.push("your vote")
            square.setAttribute("aria-label", `${PLACES[i].slice(4)}: ${label.join(", ")}`)
            square.setAttribute("aria-disabled", !canClick)
            square.style.cursor = canClick ? "pointer" : "default"
        }
        this.draw()
    }

    isFree(i) { return !!this.view && this.view.position.cells[i] === "" }

    hover(i) {
        this.hovered = i
        this.draw()
    }

    // Draws once for a frame, no matter how many times it's called.
    draw() {
        this.frame ??= requestAnimationFrame(() => {
            this.frame = undefined
            if (this.closed || !this.view) return
            if (this.drawFrame()) this.draw()
        })
    }

    // Tells if something is still moving.
    drawFrame() {
        const size = this.root.clientWidth
        const pixels = Math.round(size * (1 + 2 * MARGIN) * devicePixelRatio)
        if (this.canvas.width !== pixels) this.canvas.width = this.canvas.height = pixels
        const context = this.canvas.getContext("2d")
        const scale = pixels / (1 + 2 * MARGIN) // the board is from 0 to 1
        context.setTransform(scale, 0, 0, scale, MARGIN * scale, MARGIN * scale)
        context.clearRect(-1, -1, 3, 3)

        const { view, colors } = this
        const { cells, odds, line } = view.position
        const time = view.length > 0 ? (performance.now() - this.startedAt) / view.length : 1
        const isRolling = view.length > 0 && time < LANDED
        const target = isRolling ? Number(view.last.move) : -1
        const votes = view.votes ?? {}
        const count = sum(Object.values(votes))
        const votingTeam = view.length > 0 ? view.last.team : view.team
        let isMoving = isRolling

        for (let i = 0; i < 9; i++) {
            const wanted = count > 0 ? (votes[i] ?? 0) / count : 0
            const change = wanted - this.levels[i]
            this.levels[i] = Math.abs(change) < 0.004 || calm.matches ? wanted : this.levels[i] + change * 0.14
            isMoving ||= this.levels[i] !== wanted

            context.save()
            context.translate(i % 3 * (CELL + GAP), Math.floor(i / 3) * (CELL + GAP))
            context.scale(CELL, CELL) // and a square too
            if (isRolling && i !== target || !isRolling && line && !line.includes(i)) context.globalAlpha = 0.4
            const isWinning = !isRolling && line?.includes(i)
            const canClick = view.canVote && cells[i] === ""
            drawTile(context, colors, {
                lifted: canClick && this.hovered === i,
                level: this.levels[i],
                tint: isWinning ? colors[cells[i]] : colors.teams[votingTeam],
                isFull: isWinning,
                outline: view.myVote === String(i) || i === target ? colors.teams[votingTeam] : canClick && this.hovered === i ? colors.meh : null,
            })
            if (cells[i] === "" || i === target && time < LAND) {
                drawOdds(context, colors, odds[i])
                if (votes[i] > 0) drawVotes(context, colors, votes[i])
            } else {
                drawMark(context, colors, cells[i], i === target ? clamp((time - LAND) / (LANDED - LAND)) : 1)
            }
            context.restore()
        }
        if (isRolling) this.drawDie(context, time)
        return isMoving
    }

    drawDie(context, time) {
        const progress = calm.matches ? 1 : clamp((time - THROW) / (STOP - THROW))
        if (time < (calm.matches ? STOP : THROW)) return
        const leaving = clamp((time - LAND) / (LANDED - LAND) * 1.6)
        // it jumps a bit when it's known what it is
        const pop = 1 + 0.18 * Math.sin(Math.PI * clamp((time - STOP) / (LAND - STOP) * 1.4))
        context.save()
        context.globalAlpha = Math.min(1 - leaving, calm.matches ? 1 : progress * 12)
        this.die.draw(context, progress, { colors: this.colors, drawFace, scale: pop * (1 - leaving * 0.5) })
        context.restore()
    }
}

function makeDie({ move, outcome }, random) {
    const kinds = Object.entries(outcome.odds).flatMap(([kind, percent]) => Array(percent / 5).fill(kind))
    kinds.splice(kinds.indexOf(outcome.kind), 1)
    const middle = i => i * (CELL + GAP) + CELL / 2
    return new Die({
        kinds: [outcome.kind, ...kinds],
        size: 1,
        target: { x: middle(move % 3), y: middle(Math.floor(move / 3)) },
        radius: CELL * 0.36,
        random,
    })
}

/* drawing, everything on a square with the side of 1 */

const GAP = 0.025
const CELL = (1 - 2 * GAP) / 3

function readColors(root) {
    const style = getComputedStyle(root)
    const read = name => style.getPropertyValue(`--${name}`).trim()
    const teams = [read("team-0"), read("team-1")]
    return {
        teams, X: teams[0], O: teams[1],
        surface: read("surface"), edge: read("edge"), text: read("text"), muted: read("muted"),
        good: read("good"), meh: read("meh"), bad: read("bad"),
        font: style.fontFamily,
    }
}

function drawTile(context, colors, { lifted, level, tint, isFull, outline }) {
    const shape = y => {
        context.beginPath()
        context.roundRect(0, y, 1, 1, 0.12)
    }
    shape(lifted ? 0.045 : 0.03)
    context.fillStyle = colors.edge
    context.fill()
    if (lifted) context.translate(0, -0.02)
    shape(0)
    context.fillStyle = colors.surface
    context.fill()
    if (level > 0 || isFull) {
        context.save()
        context.clip()
        context.globalAlpha *= 0.22
        context.fillStyle = tint
        context.fillRect(0, isFull ? 0 : 1 - level, 1, 1)
        context.restore()
    }
    if (outline) {
        context.beginPath()
        context.roundRect(0.0175, 0.0175, 0.965, 0.965, 0.105)
        context.strokeStyle = outline
        context.lineWidth = 0.035
        context.stroke()
    }
}

function drawOdds(context, colors, odds) {
    for (const [i, kind] of ["good", "meh", "bad"].entries()) {
        context.save()
        context.translate(0.2 + 0.3 * i, 0.33)
        context.beginPath()
        context.arc(0, 0, 0.105, 0, 2 * Math.PI)
        context.fillStyle = colors[kind]
        context.fill()
        drawFace(context, kind, 0.105)
        context.restore()
        write(context, colors.font, colors.text, `${odds[kind]}%`, 0.2 + 0.3 * i, 0.56, 0.105)
    }
    // one for each side of the die
    const width = 0.8 / 20
    let x = 0.1
    for (const kind of ["good", "meh", "bad"]) {
        context.fillStyle = colors[kind]
        for (let i = 0; i < odds[kind] / 5; i++, x += width) {
            context.beginPath()
            context.roundRect(x + 0.005, 0.74, width - 0.01, 0.075, 0.012)
            context.fill()
        }
    }
}

// In a corner, a bit outside of the square.
function drawVotes(context, colors, count) {
    const text = count.toLocaleString()
    const height = 0.19, width = Math.max(height, 0.09 + 0.068 * text.length)
    context.beginPath()
    context.roundRect(1.03 - width, -0.04, width, height, height / 2)
    context.fillStyle = colors.text
    context.fill()
    write(context, colors.font, colors.surface, text, 1.03 - width / 2, -0.04 + height / 2, 0.115)
}

function write(context, font, color, text, x, y, size) {
    // Safari and Chrome don't draw such small letters well, so they are drawn bigger.
    context.save()
    context.translate(x, y)
    context.scale(size / 100, size / 100)
    context.font = `650 100px ${font}`
    context.textAlign = "center"
    context.textBaseline = "middle"
    context.fillStyle = color
    context.fillText(text, 0, 0)
    context.restore()
}

function drawMark(context, colors, mark, progress) {
    if (progress === 0) return
    context.strokeStyle = colors[mark]
    context.lineWidth = 0.135
    context.lineCap = "round"
    context.beginPath()
    if (mark === "X") {
        const first = clamp(progress * 2), second = clamp(progress * 2 - 1)
        context.moveTo(0.27, 0.27)
        context.lineTo(0.27 + 0.46 * first, 0.27 + 0.46 * first)
        if (second > 0) {
            context.moveTo(0.73, 0.27)
            context.lineTo(0.73 - 0.46 * second, 0.27 + 0.46 * second)
        }
    } else if (mark === "O") {
        context.arc(0.5, 0.5, 0.25, -Math.PI / 2, (2 * progress - 0.5) * Math.PI)
    }
    context.stroke()
}

// Only what's inside of the circle.
function drawFace(context, kind, radius) {
    context.fillStyle = context.strokeStyle = "#fff"
    context.lineWidth = radius * 0.19
    context.lineCap = "round"
    for (const x of [-0.36, 0.36]) {
        context.beginPath()
        context.arc(x * radius, -0.22 * radius, 0.14 * radius, 0, 2 * Math.PI)
        context.fill()
    }
    context.beginPath()
    if (kind === "good") context.arc(0, 0.06 * radius, 0.48 * radius, 0.12 * Math.PI, 0.88 * Math.PI)
    else if (kind === "bad") context.arc(0, 0.76 * radius, 0.46 * radius, 1.17 * Math.PI, 1.83 * Math.PI)
    else {
        context.moveTo(-0.38 * radius, 0.38 * radius)
        context.lineTo(0.38 * radius, 0.38 * radius)
    }
    context.stroke()
}

/* smaller things for other parts of the page */

// The size is in pixels of CSS.
function picture(size, draw) {
    const canvas = element("canvas", { "aria-hidden": "true" })
    canvas.style.width = canvas.style.height = `${size}px`
    canvas.width = canvas.height = size * 2
    const context = canvas.getContext("2d")
    context.scale(size * 2, size * 2)
    draw(context, readColors(document.body))
    return canvas
}

export function thumbnail(position) {
    const canvas = picture(120, (context, colors) => {
        for (const [i, mark] of position.cells.entries()) {
            context.save()
            context.translate(i % 3 * (CELL + GAP), Math.floor(i / 3) * (CELL + GAP))
            context.scale(CELL, CELL)
            context.beginPath()
            context.roundRect(0, 0, 1, 1, 0.12)
            context.globalAlpha = position.line?.includes(i) ? 0.25 : 0.12
            context.fillStyle = position.line?.includes(i) ? colors[mark] : colors.meh
            context.fill()
            context.globalAlpha = position.line && !position.line.includes(i) ? 0.55 : 1
            drawMark(context, colors, mark, 1)
            context.restore()
        }
    })
    canvas.style.width = canvas.style.height = ""
    return canvas
}

export function explain() {
    const odds = { good: 50, meh: 20, bad: 30 }
    const example = picture(150, (context, colors) => {
        context.scale(0.96, 0.96)
        drawTile(context, colors, { level: 0 })
        drawOdds(context, colors, odds)
    })
    const list = element("ul", {}, ...[
        ["good", "your mark lands there."],
        ["meh", "nothing happens, and the turn is over."],
        ["bad", "the mark of the other team lands there!"],
    ].map(([kind, text]) => {
        const face = picture(24, (context, colors) => {
            context.translate(0.5, 0.5)
            context.beginPath()
            context.arc(0, 0, 0.5, 0, 2 * Math.PI)
            context.fillStyle = colors[kind]
            context.fill()
            drawFace(context, kind, 0.5)
        })
        return element("li", {}, face, element("span", {}, element("b", {}, `${odds[kind]}%`), ` ${text}`))
    }))
    return [
        element("p", {}, "Three in a row win, as always. But here you can't be sure what lands on a square, because each of them has its own odds:"),
        element("div", { class: "example" }, example, list),
        element("p", {}, "A die with 20 sides decides. It has as many good, neutral and bad sides as the square you picked. The odds are the same for both teams and never change during a game."),
    ]
}
