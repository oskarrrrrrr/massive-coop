export function element(name, attributes, ...children) {
    const element = document.createElement(name)
    for (const [key, value] of Object.entries(attributes)) element.setAttribute(key, value)
    element.append(...children)
    return element
}

// Like replaceChildren, but leaves everything alone when nothing changes.
export function fill(parent, ...children) {
    const next = element("div", {}, ...children)
    if (next.innerHTML !== parent.innerHTML) parent.replaceChildren(...next.childNodes)
}
