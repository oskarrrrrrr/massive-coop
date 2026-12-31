// A die with 20 sides that rolls over a board and stops where it should. It's drawn from
// above. The number of its sides with each kind of face is the same as the odds.

const GOLDEN = (1 + Math.sqrt(5)) / 2

const cross = (a, b) => [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]]
const dot = (a, b) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2]
const minus = (a, b) => a.map((x, i) => x - b[i])
const times = (a, k) => a.map(x => x * k)
const unit = a => times(a, 1 / Math.hypot(...a))

const corners = [-1, 1].flatMap(a => [-GOLDEN, GOLDEN].flatMap(b => [[0, a, b], [a, b, 0], [b, 0, a]])).map(unit)

// Each has its corners, the center, and two directions on its surface, to draw on it.
const sides = findSides()

function findSides() {
    const edge = Math.min(...corners.slice(1).map(c => Math.hypot(...minus(c, corners[0]))))
    const areClose = (a, b) => Math.hypot(...minus(corners[a], corners[b])) < edge * 1.01
    const sides = []
    for (let a = 0; a < 12; a++) for (let b = a + 1; b < 12; b++) for (let c = b + 1; c < 12; c++) {
        if (!areClose(a, b) || !areClose(b, c) || !areClose(a, c)) continue
        const points = [corners[a], corners[b], corners[c]]
        const center = times([0, 1, 2].map(i => points[0][i] + points[1][i] + points[2][i]), 1 / 3)
        const normal = unit(center)
        const up = unit(minus(points[0], center))
        // x goes right and y goes down, like on the screen, and z to the one who looks
        sides.push({ points, center, normal, down: times(up, -1), right: cross(times(up, -1), normal) })
    }
    return sides
}

// How to turn the die so that the first side is on the top.
const FIRST_ON_TOP = [sides[0].right, sides[0].down, sides[0].normal]

const turn = (matrix, point) => matrix.map(row => dot(row, point))

// The matrix turned additionally around an axis.
function rotate(matrix, axis, angle) {
    const cos = Math.cos(angle), sin = Math.sin(angle)
    const [x, y, z] = axis
    const rotation = [
        [cos + x * x * (1 - cos), x * y * (1 - cos) - z * sin, x * z * (1 - cos) + y * sin],
        [y * x * (1 - cos) + z * sin, cos + y * y * (1 - cos), y * z * (1 - cos) - x * sin],
        [z * x * (1 - cos) - y * sin, z * y * (1 - cos) + x * sin, cos + z * z * (1 - cos)],
    ]
    return rotation.map(row => [0, 1, 2].map(i => row[0] * matrix[0][i] + row[1] * matrix[1][i] + row[2] * matrix[2][i]))
}

const BOUNCES = 3 // from the edges of the board

export class Die {
    // The kinds are of all sides, the first one ends on the top. Everything is measured
    // in the same units as the size of the board. The same random gives the same roll.
    constructor({ kinds, size, target, radius, random }) {
        this.radius = radius
        this.kinds = [kinds[0], ...shuffled(kinds.slice(1), random)]
        this.path = findPath(size, target, radius, random)
        this.length = this.path.reduce((sum, part) => sum + part.length, 0)
    }

    // The progress goes from 0 to 1.
    draw(context, progress, { colors, drawFace, scale = 1 }) {
        let distance = this.length * (1 - (1 - progress) ** 2.4)
        let part
        for (part of this.path) {
            if (distance <= part.length || part === this.path.at(-1)) break
            distance -= part.length
        }
        const x = part.x + part.dx * distance, y = part.y + part.dy * distance
        const matrix = rotate(part.matrix, part.axis, distance / this.radius)
        // it jumps, less and less
        const height = Math.abs(Math.cos(progress ** 0.7 * Math.PI * 4.5)) * (1 - progress) ** 2 * 1.6
        const radius = this.radius * scale * (1 + height * 0.35)

        const away = this.radius * scale * (0.14 + height * 0.7)
        const shadow = context.createRadialGradient(x + away, y + away * 1.4, radius * 0.5, x + away, y + away * 1.4, radius * (1.1 + height * 0.4))
        shadow.addColorStop(0, `rgba(0, 0, 0, ${0.4 / (1 + height)})`)
        shadow.addColorStop(1, "rgba(0, 0, 0, 0)")
        context.fillStyle = shadow
        context.fillRect(x - 3 * radius, y - 3 * radius, 7 * radius, 7 * radius)

        for (const [i, side] of sides.entries()) {
            const normal = turn(matrix, side.normal)
            if (normal[2] <= 0.02) continue
            const light = 0.62 + 0.38 * Math.max(0, dot(normal, LIGHT))
            const points = side.points.map(point => turn(matrix, point))
            context.beginPath()
            for (const point of points) context.lineTo(x + point[0] * radius, y + point[1] * radius)
            context.closePath()
            context.fillStyle = darker(colors[this.kinds[i]], light)
            context.fill()
            context.strokeStyle = "#fff6"
            context.lineWidth = radius * 0.035
            context.lineJoin = "round"
            context.stroke()

            context.save()
            const center = turn(matrix, side.center), right = turn(matrix, side.right), down = turn(matrix, side.down)
            context.transform(
                right[0] * radius, right[1] * radius, down[0] * radius, down[1] * radius,
                x + center[0] * radius, y + center[1] * radius,
            )
            context.globalAlpha *= 0.35 + 0.65 * normal[2]
            drawFace(context, this.kinds[i], 0.26)
            context.restore()
        }
    }
}

// The color is like #1f9d63.
function darker(color, light) {
    const parts = [1, 3, 5].map(i => Math.round(parseInt(color.slice(i, i + 2), 16) * light))
    return `rgb(${parts})`
}

const LIGHT = unit([-0.4, -0.6, 0.8])

// Goes back from the target, bounces from the edges and leaves the board.
function findPath(size, target, radius, random) {
    let { x, y } = target
    const angle = (0.12 + 0.26 * random() + 0.5 * Math.floor(4 * random())) * Math.PI // never along an edge
    let dx = Math.cos(angle), dy = Math.sin(angle) // forward, so it goes against them
    let matrix = FIRST_ON_TOP
    const path = []
    for (let i = 0; i <= BOUNCES; i++) {
        const isFirst = i === BOUNCES
        const [low, high] = isFirst ? [-2 * radius, size + 2 * radius] : [radius, size - radius]
        const lengthX = dx > 0 ? (x - low) / dx : (x - high) / dx
        const lengthY = dy > 0 ? (y - low) / dy : (y - high) / dy
        const length = Math.max(0, Math.min(lengthX, lengthY))
        x -= dx * length
        y -= dy * length
        const axis = [-dy, dx, 0] // it rolls without sliding
        matrix = rotate(matrix, axis, -length / radius)
        path.unshift({ x, y, dx, dy, length, axis, matrix })
        if (lengthX < lengthY) dx = -dx
        else dy = -dy
    }
    return path
}

function shuffled(items, random) {
    for (let i = items.length - 1; i > 0; i--) {
        const j = Math.floor(random() * (i + 1));
        [items[i], items[j]] = [items[j], items[i]]
    }
    return items
}

// Random numbers that are the same for everybody who has the same seed (mulberry32).
export function makeRandom(seed) {
    return () => {
        seed = seed + 0x6D2B79F5 | 0
        let t = Math.imul(seed ^ seed >>> 15, 1 | seed)
        t = t + Math.imul(t ^ t >>> 7, 61 | t) ^ t
        return ((t ^ t >>> 14) >>> 0) / 2 ** 32
    }
}
