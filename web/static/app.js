// Shows what the address says: #crowd, #solo, #history or #game-<number>.

import { History, Replay } from "./history.js"
import { Play } from "./play.js"

const main = document.querySelector("main")
const rules = document.getElementById("rules")
const GAME = "probabilistic-tic-tac-toe" // only for the rules, the rest is told by the server

let view

function show() {
    view?.close()
    const page = location.hash.slice(1) || "crowd"
    const [, game] = page.match(/^game-(\d+)$/) ?? []
    if (game) view = new Replay(main, game)
    else if (page === "history") view = new History(main)
    else view = new Play(main, page === "solo" ? "solo" : "crowd")
    for (const link of document.querySelectorAll("nav a")) {
        const current = link.hash === "#" + page || game && link.hash === "#history"
            || link.hash === "#crowd" && view.mode === "crowd"
        if (current) link.setAttribute("aria-current", "page")
        else link.removeAttribute("aria-current")
    }
    scrollTo(0, 0)
}

async function showRules() {
    const { explain } = await import(`./games/${GAME}.js`)
    rules.querySelector(".game-rules").replaceChildren(...explain())
    if (!rules.open) rules.showModal()
    rules.scrollTop = 0
}

document.getElementById("show-rules").onclick = showRules
rules.onclick = event => { if (event.target === rules) rules.close() } // outside of it

addEventListener("hashchange", show)
show()

const KNOWS_RULES = "knows-rules"
if (!read(KNOWS_RULES)) showRules()
rules.onclose = () => {
    try { localStorage.setItem(KNOWS_RULES, "yes") } catch {}
}

function read(key) {
    try { return localStorage.getItem(key) } catch { return "yes" } // it can be forbidden
}
