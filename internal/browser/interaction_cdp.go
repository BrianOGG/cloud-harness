package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

const interactionTimeout = 5 * time.Second

var _ InteractionRuntime = (*chromiumRuntime)(nil)

func (r *chromiumRuntime) Click(ctx context.Context, opts ClickOptions) (Page, error) {
	events, err := opts.events()
	if err != nil {
		return Page{}, err
	}
	return r.interact(ctx, events)
}

func (r *chromiumRuntime) Type(ctx context.Context, opts TypeOptions) (Page, error) {
	events, err := opts.events()
	if err != nil {
		return Page{}, err
	}
	return r.interact(ctx, events)
}

func (r *chromiumRuntime) Scroll(ctx context.Context, opts ScrollOptions) (Page, error) {
	if opts.X == 0 && opts.Y == 0 {
		width, height := r.viewportSize()
		opts.X, opts.Y = float64(width)/2, float64(height)/2
	}
	event, err := opts.event()
	if err != nil {
		return Page{}, err
	}
	return r.interact(ctx, []InputEvent{event})
}

func (r *chromiumRuntime) interact(ctx context.Context, events []InputEvent) (Page, error) {
	if err := ValidateInputEvents(events); err != nil {
		return Page{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, interactionTimeout)
	defer cancel()
	r.opMu.Lock()
	defer r.opMu.Unlock()
	if err := r.failure(); err != nil {
		return Page{}, err
	}
	if err := r.dispatchInputLocked(callCtx, events); err != nil {
		return Page{}, err
	}
	page, err := r.info(callCtx)
	if err != nil {
		return Page{}, fmt.Errorf("read browser page after input: %w", err)
	}
	return page, nil
}

// ReadDOM evaluates a fixed extractor in the page and returns only a compact
// accessibility/text projection. Page-controlled strings never become code:
// there are no caller-supplied selectors or expressions in this path.
func (r *chromiumRuntime) ReadDOM(ctx context.Context, opts DOMOptions) (DOMSnapshot, error) {
	normalized, err := opts.Normalize()
	if err != nil {
		return DOMSnapshot{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, domReadTimeout)
	defer cancel()
	r.opMu.Lock()
	defer r.opMu.Unlock()
	if err := r.failure(); err != nil {
		return DOMSnapshot{}, err
	}
	var response struct {
		Result struct {
			Type    string          `json:"type"`
			Subtype string          `json:"subtype"`
			Value   json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails json.RawMessage `json:"exceptionDetails"`
	}
	expression := fmt.Sprintf(readDOMExpression, normalized.MaxNodes, normalized.MaxBytes)
	if err := r.conn.call(callCtx, r.cdpSession, "Runtime.evaluate", map[string]any{
		"expression": expression, "returnByValue": true, "includeCommandLineAPI": false, "silent": true,
	}, &response); err != nil {
		return DOMSnapshot{}, fmt.Errorf("read browser DOM: %w", err)
	}
	if len(response.ExceptionDetails) > 0 || response.Result.Type == "object" && response.Result.Subtype == "error" {
		// Exception descriptions can contain page-controlled values. Do not
		// propagate them into tool errors, audit payloads, or ordinary logs.
		return DOMSnapshot{}, fmt.Errorf("read browser DOM: page evaluation failed")
	}
	if len(response.Result.Value) == 0 || string(response.Result.Value) == "null" {
		return DOMSnapshot{}, fmt.Errorf("read browser DOM: empty page result")
	}
	var snapshot DOMSnapshot
	if err := json.Unmarshal(response.Result.Value, &snapshot); err != nil {
		return DOMSnapshot{}, fmt.Errorf("read browser DOM: invalid page result")
	}
	return boundDOMSnapshot(snapshot, normalized), nil
}

// readDOMExpression is intentionally fixed code. It bounds traversal while the
// page is being walked, filters non-accessible/hidden content, treats common
// controls as atomic accessibility nodes, and measures actual UTF-8 bytes.
const readDOMExpression = `(() => {
  const MAX_NODES = %d;
  const MAX_BYTES = %d;
  const MAX_LINE_CHARS = 512;
  const encoder = new TextEncoder();
  const lines = [];
  let bytes = 0;
  let nodes = 0;
  let truncated = false;
  let stopped = false;

  function add(value) {
    if (stopped) return;
    let text = String(value == null ? "" : value);
    let clipped = false;
    // Bound normalization work as well as output for very large text nodes or
    // editable values. Content beyond this prefix is reported as truncated.
    if (text.length > MAX_LINE_CHARS * 4) {
      text = text.slice(0, MAX_LINE_CHARS * 4);
      clipped = true;
    }
    text = text.replace(/\s+/g, " ").trim();
    if (!text) return;
    if (text.length > MAX_LINE_CHARS) {
      text = text.slice(0, MAX_LINE_CHARS);
      clipped = true;
    }
    const remaining = MAX_BYTES - bytes;
    if (encoder.encode(text).byteLength > remaining) {
      let low = 0;
      let high = text.length;
      while (low < high) {
        const middle = Math.ceil((low + high) / 2);
        if (encoder.encode(text.slice(0, middle)).byteLength <= remaining) low = middle;
        else high = middle - 1;
      }
      text = text.slice(0, low);
      truncated = true;
    }
    if (text) {
      lines.push(text);
      bytes += encoder.encode(text).byteLength;
    }
    if (clipped || bytes >= MAX_BYTES) truncated = true;
    if (bytes >= MAX_BYTES) stopped = true;
  }

  function accessibleName(element) {
    const labelledBy = element.getAttribute("aria-labelledby");
    if (labelledBy) {
      const names = labelledBy.split(/\s+/).map((id) => {
        const target = document.getElementById(id);
        return target ? target.textContent : "";
      }).filter(Boolean);
      if (names.length) return names.join(" ").replace(/\s+/g, " ").trim();
    }
    for (const attribute of ["aria-label", "alt", "title", "placeholder"]) {
      const value = element.getAttribute(attribute);
      if (value && value.trim()) return value.replace(/\s+/g, " ").trim();
    }
    return "";
  }

  function visible(element) {
    if (element.hidden || element.inert || element.hasAttribute("inert") || element.getAttribute("aria-hidden") === "true") return false;
    if (element.tagName === "INPUT" && element.type === "hidden") return false;
    const style = getComputedStyle(element);
    return style.display !== "none" && style.visibility !== "hidden" && style.visibility !== "collapse" && Number(style.opacity || "1") !== 0;
  }

  function roleFor(element) {
    const explicit = element.getAttribute("role");
    if (explicit && explicit !== "presentation" && explicit !== "none") return explicit;
    switch (element.tagName) {
      case "A": return element.hasAttribute("href") ? "link" : "";
      case "BUTTON": return "button";
      case "SUMMARY": return "button";
      case "H1": case "H2": case "H3": case "H4": case "H5": case "H6": return "heading";
      case "IMG": return "img";
      case "NAV": return "navigation";
      case "MAIN": return "main";
      case "ASIDE": return "complementary";
      case "FORM": return "form";
      case "DIALOG": return "dialog";
      case "UL": case "OL": return "list";
      case "LI": return "listitem";
      case "TABLE": return "table";
      case "TR": return "row";
      case "TH": return "columnheader";
      case "TD": return "cell";
      default: return "";
    }
  }

  function inputRole(element) {
    switch (element.type) {
      case "button": case "submit": case "reset": case "image": return "button";
      case "checkbox": return "checkbox";
      case "radio": return "radio";
      case "range": return "slider";
      case "number": return "spinbutton";
      case "search": return "searchbox";
      case "email": case "tel": case "url": case "text": return "textbox";
      default: return "textbox";
    }
  }

  function visit(element) {
    if (stopped) return;
    if (nodes >= MAX_NODES) {
      truncated = true;
      stopped = true;
      return;
    }
    nodes++;
    if (!visible(element)) return;
    const tag = element.tagName;
    if (["SCRIPT", "STYLE", "NOSCRIPT", "TEMPLATE", "HEAD", "META", "LINK", "TITLE", "BASE", "SVG", "PATH"].includes(tag)) return;
    if (tag === "IFRAME" || tag === "OBJECT" || tag === "EMBED") {
      add((tag === "IFRAME" ? "iframe" : tag.toLowerCase()) + ": [embedded document omitted]");
      truncated = true;
      return;
    }

    if (tag === "INPUT") {
      const role = inputRole(element);
      const name = accessibleName(element);
      if (element.type === "password") {
        add(role + ": [password value omitted]" + (name ? " " + name : ""));
      } else if (element.type === "checkbox" || element.type === "radio") {
        add(role + ": " + (element.checked ? "checked" : "not checked") + (name ? " " + name : ""));
      } else if (element.type === "file") {
        add(role + ": [file value omitted]" + (name ? " " + name : ""));
      } else if (element.type === "button" || element.type === "submit" || element.type === "reset") {
        add(role + ": " + (name || element.value || "[unnamed]"));
      } else if (element.type === "range" || element.type === "number") {
        add(role + ": " + (element.value || "[empty]") + (name ? " " + name : ""));
      } else {
        add(role + ": " + (element.value || name || "[empty]"));
      }
      return;
    }
    if (tag === "TEXTAREA") {
      add("textbox: " + (element.value || accessibleName(element) || "[empty]"));
      return;
    }
    if (tag === "SELECT") {
      const selected = Array.from(element.selectedOptions || []).map((option) => option.textContent).join(", ");
      add((element.multiple ? "listbox" : "combobox") + ": " + (selected || accessibleName(element) || "[empty]"));
      return;
    }

    const role = roleFor(element);
    const name = accessibleName(element);
    if (role === "link" || role === "button" || role === "heading" || role === "img" || role === "columnheader" || role === "cell") {
      add(role + ": " + (name || element.textContent || element.getAttribute("alt") || "[unnamed]"));
      return;
    }
    if (role) add(role + (name ? ": " + name : ""));
    for (const child of element.childNodes) {
      if (stopped) break;
      if (child.nodeType === Node.TEXT_NODE) add(child.nodeValue);
      else if (child.nodeType === Node.ELEMENT_NODE) visit(child);
    }
  }

  const root = document.body || document.documentElement;
  if (root) visit(root);
  const url = String(location.href || "");
  const title = String(document.title || "");
  if (url.length > 2048 || title.length > 512) truncated = true;
  return {
    url: url.slice(0, 2048),
    title: title.slice(0, 512),
    text: lines.join("\n"),
    truncated: truncated,
    nodes: nodes
  };
})()`
