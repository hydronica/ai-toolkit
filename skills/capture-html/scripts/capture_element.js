/**
 * Capture one DOM element to PNG in the browser. Used via chrome-devtools
 * evaluate_script sourcePath after window.__captureHtmlElement is set.
 *
 * Input (window.__captureHtmlElement):
 *   filename: string — download filename (required when download is true)
 *   download: boolean — trigger <a download> (default true; avoids huge MCP payloads)
 *   scale: number — device pixel ratio for render (default 2)
 *   selector: optional CSS selector
 *   titleText: optional visible title to locate a card (e.g. chart heading)
 *   titleExact: boolean — exact match on titleText (default true)
 *   preferTableRoot: boolean — walk ancestors until a <table> is found (default false)
 *
 * Provide selector and/or titleText. titleText resolves to a heading node, then walks up
 * to a card root (table parent, or nearest section/article, or heading grandparent).
 *
 * Returns:
 *   { ok, width, height, method, downloaded, b64Len, pngBase64? }
 *   pngBase64 is omitted when download is true unless the image is small (< 80k base64 chars).
 */
async () => {
  const input = window.__captureHtmlElement;
  if (!input) {
    throw new Error("error: missing window.__captureHtmlElement; set the payload step first");
  }

  const scale = input.scale ?? 2;
  const download = input.download !== false;
  const filename = input.filename || "capture-element.png";

  function findByTitle(titleText, exact) {
    const nodes = document.querySelectorAll(
      "h1,h2,h3,h4,h5,h6,[role='heading'],div,span",
    );
    for (const el of nodes) {
      const t = (el.textContent || "").trim();
      if (!t) continue;
      if (exact ? t === titleText : t.includes(titleText)) {
        return el;
      }
    }
    return null;
  }

  function resolveCardRoot(heading, preferTableRoot) {
    let card = heading;
    if (preferTableRoot) {
      while (card && !card.querySelector("table")) {
        card = card.parentElement;
      }
    }
    if (!card) card = heading;
    if (!card.querySelector("table") && preferTableRoot) {
      card =
        heading.closest("[class*='card' i],[class*='Card'],section,article") ||
        heading.parentElement?.parentElement ||
        heading.parentElement;
    }
    return card || heading;
  }

  let root = null;
  if (input.selector) {
    root = document.querySelector(input.selector);
    if (!root) {
      throw new Error(`error: no element for selector: ${input.selector}`);
    }
  } else if (input.titleText) {
    const heading = findByTitle(input.titleText, input.titleExact !== false);
    if (!heading) {
      throw new Error(`error: no element with title: ${input.titleText}`);
    }
    root = resolveCardRoot(heading, input.preferTableRoot === true);
  } else {
    throw new Error("error: set selector and/or titleText on window.__captureHtmlElement");
  }

  const rect = root.getBoundingClientRect();
  if (rect.width < 2 || rect.height < 2) {
    throw new Error("error: target element has zero size; scroll into view and wait for data");
  }

  root.scrollIntoView({ block: "center", inline: "nearest" });
  await new Promise((r) => setTimeout(r, 500));

  if (!window.html2canvas) {
    await new Promise((resolve, reject) => {
      const s = document.createElement("script");
      s.src =
        "https://cdnjs.cloudflare.com/ajax/libs/html2canvas/1.4.1/html2canvas.min.js";
      s.onload = resolve;
      s.onerror = () => reject(new Error("error: failed to load html2canvas"));
      document.head.appendChild(s);
    });
  }

  const canvas = await window.html2canvas(root, {
    scale,
    useCORS: true,
    logging: false,
    backgroundColor: "#ffffff",
  });

  const pngBase64 = canvas.toDataURL("image/png").split(",")[1];
  const result = {
    ok: true,
    width: canvas.width,
    height: canvas.height,
    method: "html2canvas",
    b64Len: pngBase64.length,
    downloaded: false,
  };

  const smallEnoughToReturn = pngBase64.length < 80_000;

  if (download) {
    const a = document.createElement("a");
    a.href = `data:image/png;base64,${pngBase64}`;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    a.remove();
    result.downloaded = true;
    window.__captureHtmlElementPngB64 = pngBase64;
    if (smallEnoughToReturn) {
      result.pngBase64 = pngBase64;
    }
    return result;
  }

  result.pngBase64 = pngBase64;
  return result;
};