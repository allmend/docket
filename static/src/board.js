/**
 * board.js — SortableJS wiring for the Docket kanban/scrum board and backlog page.
 *
 * board(boardID, sprintID):
 *   Used on the board view. Wires sprint columns as full drag targets and the
 *   virtual backlog column as a source-only list.
 *   - Sprint column drop: POST /tickets/:id/move
 *   - Backlog → sprint column drop: POST /tickets/:id/sprint-place (assigns sprint + moves)
 *
 * backlogList():
 *   Used on the backlog page. Wires the flat ticket list for position reordering.
 *   - Drop: POST /tickets/:id/move (keeps same column_id, updates position only)
 */

import Sortable from "sortablejs";

// SortableJS sets this.el = null on destroy(), but stale dragover listeners can
// still fire afterward. Patch the prototype so _onDragOver is a no-op when the
// instance has been destroyed, preventing "lastElementChild of null" crashes.
{
  const orig = Sortable.prototype._onDragOver;
  if (orig) {
    Sortable.prototype._onDragOver = function (evt) {
      if (this.el) orig.call(this, evt);
    };
  }
}

// neighbourPositions reads the fractional positions either side of a dropped
// card so the server can place it between them. With visibleOnly, hidden rows
// are skipped — the backlog renders a normal and a refine row for the same
// ticket, and only one of them is ever visible. nextID names the ticket below
// the drop, so the server can find the slot again if it has to rebalance —
// positions alone can tie across columns.
function neighbourPositions(listEl, ticketEl, visibleOnly = false) {
  let siblings = Array.from(listEl.querySelectorAll("[data-ticket-id]"));
  if (visibleOnly) siblings = siblings.filter((el) => el.offsetParent !== null);
  const idx = siblings.indexOf(ticketEl);
  const next = idx < siblings.length - 1 ? siblings[idx + 1] : null;
  return {
    siblings,
    idx,
    prevPos: idx > 0 ? parseFloat(siblings[idx - 1].dataset.position || "0") : 0,
    nextPos: next ? parseFloat(next.dataset.position || "0") : 0,
    nextID: next ? next.dataset.ticketId : "",
  };
}

// dropParams builds the form body for /move and /sprint-place.
function dropParams(fields, { prevPos, nextPos, nextID }) {
  return new URLSearchParams({ ...fields, prev_pos: String(prevPos), next_pos: String(nextPos), next_id: nextID || "" });
}

// avatarColor mirrors the Go func in internal/api/templatefuncs.go — keep the
// two in sync. Hue mixes hashes of the full name, the initials, and the number
// of name parts; the hsl() output matches the server's hex within rounding.
function fnv1a(s) {
  let h = 0x811c9dc5;
  for (const b of new TextEncoder().encode(s)) {
    h ^= b;
    h = Math.imul(h, 0x01000193) >>> 0;
  }
  return h >>> 0;
}

function avatarColor(name) {
  const words = (name || "").split(/\s+/).filter(Boolean);
  if (!words.length) return "#8957e5";
  const r0 = Array.from(words[0]);
  const rl = Array.from(words[words.length - 1]);
  const ini = (words.length === 1 ? r0.slice(0, 2).join("") : r0[0] + rl[0]).toUpperCase();
  const full = fnv1a(words.join(" ").toLowerCase());
  const M = 4294967296; // Go does uint32 arithmetic — wrap before the mod
  const hue = ((full + ((fnv1a(ini.toLowerCase()) * 131) % M) + words.length * 977) % M) % 360;
  const sat = 52 + ((full >>> 9) % 18);
  const lig = 60 + ((full >>> 17) % 12);
  return `hsl(${hue} ${sat}% ${lig}%)`;
}
window.avatarColor = avatarColor;

// Each filter's name is its URL parameter. Names can contain commas, so those
// are joined with "|".
const FILTER_SEPARATORS = { assignees: "|", priority: ",", tags: "|", epics: "," };

// A card's values for a filter, from its data attributes.
function cardValues(card, kind) {
  const raw = kind === "epics" ? card.dataset.epic : card.dataset[kind];
  return (raw || "").split("|").filter(Boolean);
}

// Show how many cards a list has, and their points, in its column's header. A
// filtered board counts only what it shows.
function showColumnTotals(list, container) {
  const cards = [...list.querySelectorAll("[data-ticket-id]")].filter((c) => !c.classList.contains("hidden"));
  const badge = container?.querySelector("[data-column-count]");
  if (badge) badge.textContent = cards.length;
  const ptsBadge = container?.querySelector("[data-column-points]");
  if (ptsBadge) {
    const pts = cards.reduce((sum, c) => sum + (parseFloat(c.dataset.points) || 0), 0);
    ptsBadge.textContent = pts ? `${pts} pt` : "";
    ptsBadge.classList.toggle("hidden", pts === 0);
  }
}

// The versions of the board's head and columns that the page has, sent along when
// it refreshes so the server only returns what changed. See boardparts.go.
function boardVersions(root) {
  const head = root.querySelector("[data-board-head]");
  if (!head) return "";
  const columns = [...root.querySelectorAll("[data-column-version]")].map((c) => c.dataset.columnVersion);
  return [head.dataset.boardHead, ...columns].join(",");
}

// A dragged card changes the page before the server has answered. Forgetting the
// column's version makes the next refresh fetch it, also when the move failed.
function forgetColumnVersion(list) {
  const column = list.closest("[data-column-version]");
  if (column) column.dataset.columnVersion = "";
}

function board(boardID, sprintID) {
  return {
    boardID,
    sprintID,
    sortables: [],

    // Selected values per filter. A card must match every filter that has a
    // selection, and matches a filter when it has any of the selected values.
    filters: { assignees: [], priority: [], tags: [], epics: [] },
    filterMaxAgeDays: 0,
    // Which filter's list is open. Kept here, not in the bar, because the bar is
    // inside the part of the page that is re-fetched.
    openFilter: "",

    init() {
      this._loadFromURL();
      this.initSortables();
      if (this.activeFilterCount() > 0) this.applyFilters();

      // Only reinitialize when the board columns container is swapped.
      // Firing on every htmx:afterSwap (modal loads, comment posts, etc.) destroys
      // and recreates Sortables unnecessarily, and if that happens mid-drag,
      // SortableJS's _onDragOver accesses a null parentNode and crashes.
      const boardSwapped = () => {
        this.initSortables();
        this.applyFilters();
        this.updateCommittedBar();
      };
      const onSwap = (e) => {
        const t = e.detail.target;
        if (!(t && (t.id === "board-columns" || t.querySelector?.(".ticket-list, .backlog-ticket-list")))) return;
        if (Sortable.dragged) {
          // Board swapped while a drag is active — defer until drag ends.
          document.addEventListener("dragend", boardSwapped, { once: true });
        } else {
          boardSwapped();
        }
      };
      document.addEventListener("htmx:afterSwap", onSwap);
      document.addEventListener("htmx:oobAfterSwap", onSwap); // single columns

      document.addEventListener("htmx:configRequest", (e) => {
        if (e.detail.elt.id !== "board-columns") return;
        const have = boardVersions(e.detail.elt);
        if (have) e.detail.parameters.have = have;
      });
    },

    // The people on the board's cards, plus any selected one who no longer is.
    boardAssignees() {
      const seen = new Set(this.filters.assignees);
      document.querySelectorAll("[data-assignees]").forEach((el) => cardValues(el, "assignees").forEach((n) => seen.add(n)));
      return [...seen].sort((a, b) => a.localeCompare(b));
    },

    // The epics the board's cards are part of, from any workspace.
    boardEpics() {
      const titles = new Map(this.filters.epics.map((ref) => [ref, ref]));
      document.querySelectorAll("[data-epic]").forEach((el) => {
        if (el.dataset.epic) titles.set(el.dataset.epic, el.dataset.epicTitle);
      });
      return [...titles].map(([ref, title]) => ({ ref, title })).sort((a, b) => a.title.localeCompare(b.title));
    },

    activeFilterCount() {
      return Object.values(this.filters).reduce((n, v) => n + v.length, 0) + (this.filterMaxAgeDays > 0 ? 1 : 0);
    },

    toggleFilter(kind, value) {
      const selected = this.filters[kind];
      const idx = selected.indexOf(value);
      if (idx === -1) selected.push(value);
      else selected.splice(idx, 1);
      this.applyFilters();
    },

    // What is selected in a filter, for its button.
    filterSummary(kind) {
      const selected = this.filters[kind];
      if (kind === "priority") {
        const labels = { critical: "P0", high: "P1", medium: "P2", low: "P3" };
        return selected.map((p) => labels[p] || p).sort().join(", ");
      }
      if (kind === "epics" && selected.length) {
        return this.boardEpics().filter((e) => selected.includes(e.ref)).map((e) => e.title).join(", ");
      }
      return selected.join(", ");
    },

    clearFilters() {
      Object.keys(this.filters).forEach((kind) => { this.filters[kind] = []; });
      this.filterMaxAgeDays = 0;
      this.applyFilters();
    },

    // Persist filter state in the URL so filters survive reload and are shareable.
    _syncURL() {
      const url = new URL(window.location.href);
      for (const [kind, selected] of Object.entries(this.filters)) {
        if (selected.length) url.searchParams.set(kind, selected.join(FILTER_SEPARATORS[kind]));
        else url.searchParams.delete(kind);
      }
      url.searchParams.delete("tracks");
      if (this.filterMaxAgeDays > 0) url.searchParams.set("age", this.filterMaxAgeDays);
      else url.searchParams.delete("age");
      history.replaceState(null, "", url.toString());
    },

    _loadFromURL() {
      const p = new URLSearchParams(window.location.search);
      for (const kind of Object.keys(this.filters)) {
        let raw = p.get(kind);
        if (kind === "tags") raw = raw || p.get("tracks"); // "tracks" in links from before 0.20
        if (raw) this.filters[kind] = raw.split(FILTER_SEPARATORS[kind]).filter(Boolean);
      }
      const age = p.get("age");
      if (age) this.filterMaxAgeDays = parseInt(age) || 0;
    },

    applyFilters() {
      const now = Date.now() / 1000;
      const active = Object.entries(this.filters).filter(([, selected]) => selected.length > 0);

      document.querySelectorAll(".ticket-list, .backlog-ticket-list").forEach((list) => {
        list.querySelectorAll("[data-ticket-id]").forEach((card) => {
          let show = active.every(([kind, selected]) => cardValues(card, kind).some((v) => selected.includes(v)));
          if (show && this.filterMaxAgeDays > 0) {
            const ageDays = (now - parseInt(card.dataset.createdUnix || 0)) / 86400;
            // The age filter is a maximum: tickets older than N days are hidden.
            if (ageDays > this.filterMaxAgeDays) show = false;
          }
          card.classList.toggle("hidden", !show);
        });
        showColumnTotals(list, list.parentElement);
      });

      this._syncURL();
    },

    initSortables() {
      // Calling Sortable.create while a drag is in progress corrupts SortableJS's
      // internal state: the global _onDragOver handler fires during construction
      // and tries to access a parentNode that the ongoing drag has set to null.
      if (Sortable.dragged) return;

      this.sortables.forEach((s) => { try { s.destroy(); } catch (_) {} });
      this.sortables = [];

      // Backlog column — source-only: can drag out, cannot drop in.
      const backlogEl = document.querySelector(".backlog-ticket-list");
      if (backlogEl) {
        try {
          this.sortables.push(Sortable.create(backlogEl, {
            group: { name: "tickets", pull: true, put: true },
            animation: 150,
            ghostClass: "opacity-30",
            dragClass: "shadow-2xl",
            onEnd: (evt) => this.onDrop(evt),
          }));
        } catch (_) {}
      }

      // Sprint / kanban columns — normal drag targets.
      document.querySelectorAll(".ticket-list").forEach((el) => {
        try {
          this.sortables.push(Sortable.create(el, {
            group: "tickets",
            animation: 150,
            ghostClass: "opacity-30",
            dragClass: "shadow-2xl",
            onEnd: (evt) => this.onDrop(evt),
          }));
        } catch (_) {}
      });
    },

    onDrop(evt) {
      const ticketEl = evt.item;
      const ticketID = ticketEl.dataset.ticketId;
      const toEl = evt.to;
      const fromEl = evt.from;
      const toColumnID = toEl.dataset.columnId;
      const fromColumnID = fromEl.dataset.columnId;
      const slot = neighbourPositions(toEl, ticketEl);
      forgetColumnVersion(fromEl);
      forgetColumnVersion(toEl);

      if (toColumnID === "backlog" && fromColumnID === "backlog") {
        // Reorder within the backlog — persist position only.
        const params = dropParams({ column_id: ticketEl.dataset.ticketColumnId }, slot);
        fetch(`/tickets/${ticketID}/move`, { method: "POST", body: params })
          .then((res) => {
            if (!res.ok) console.error("backlog reorder failed", res.status);
          });
      } else if (toColumnID === "backlog") {
        // Returning from a sprint column to the backlog — un-assign from sprint,
        // then persist the backlog position so refresh doesn't reorder the ticket.
        const columnID = ticketEl.dataset.ticketColumnId || fromEl.dataset.columnId || "";
        fetch(`/tickets/${ticketID}/sprint`, { method: "POST", body: new URLSearchParams({ sprint_id: "" }) })
          .then((res) => {
            if (!res.ok) { console.error("sprint-unassign failed", res.status); return null; }
            if (!columnID) return res; // no column to move to, skip position update
            return fetch(`/tickets/${ticketID}/move`, {
              method: "POST",
              body: dropParams({ column_id: columnID }, slot),
            });
          })
          .then((res) => {
            if (!res) return;
            if (!res.ok) { console.error("backlog position update failed", res.status); return; }
            const pos = res.headers.get("X-New-Position");
            if (pos) ticketEl.dataset.position = pos;
            this.updateColumnCounts(fromEl, toEl);
            this.refreshIfDoneChanged(fromEl, toEl);
          });
      } else if (this.sprintID) {
        // Moving into a sprint column — always use sprint-place so sprint_id is set
        // regardless of whether the ticket came from the backlog or another sprint column.
        const params = dropParams({ sprint_id: this.sprintID, column_id: toColumnID }, slot);
        fetch(`/tickets/${ticketID}/sprint-place`, { method: "POST", body: params })
          .then((res) => {
            if (!res.ok) { console.error("sprint-place failed", res.status); return res; }
            const pos = res.headers.get("X-New-Position");
            if (pos) ticketEl.dataset.position = pos;
            this.updateColumnCounts(fromEl, toEl);
            this.refreshIfDoneChanged(fromEl, toEl);
            return res;
          });
      } else {
        // Kanban / blank board — plain column move.
        const params = dropParams({ column_id: toColumnID }, slot);
        fetch(`/tickets/${ticketID}/move`, { method: "POST", body: params })
          .then((res) => {
            if (!res.ok) { console.error("move failed", res.status); return res; }
            const pos = res.headers.get("X-New-Position");
            if (pos) ticketEl.dataset.position = pos;
            this.updateColumnCounts(fromEl, toEl);
            this.refreshIfDoneChanged(fromEl, toEl);
            return res;
          });
      }
    },

    updateColumnCounts(fromEl, toEl) {
      const update = (listEl) => {
        // Sprint columns: badge is inside parentElement (column container).
        // Backlog column: badge is in the section header, so one level further up.
        const container = listEl.parentElement?.querySelector("[data-column-count]")
          ? listEl.parentElement
          : listEl.parentElement?.parentElement;
        showColumnTotals(listEl, container);
      };
      update(fromEl);
      if (toEl !== fromEl) update(toEl);
      this.updateCommittedBar();
    },

    // Recompute the "committed" stat in the planning context bar from the cards
    // currently in the DOM. No-op on pages without the bar (active board, kanban).
    // Recompute the planning bar's committed points against the team's fixed
    // sprint capacity (data-committed-capacity, set in workspace settings).
    updateCommittedBar() {
      const ptsEl = document.querySelector("[data-committed-points]");
      if (!ptsEl) return;
      let committed = 0;
      let tickets = 0;
      document.querySelectorAll(".ticket-list [data-ticket-id]").forEach((c) => {
        committed += parseInt(c.dataset.points || "0", 10);
        tickets++;
      });
      ptsEl.textContent = committed;
      const cap = parseInt(document.querySelector("[data-committed-capacity]")?.dataset.committedCapacity || "0", 10);
      const bar = document.querySelector("[data-committed-bar]");
      if (bar) {
        bar.style.width = (cap > 0 ? Math.min((committed / cap) * 100, 100) : 0).toFixed(1) + "%";
        // Over capacity reads as a warning, not progress.
        bar.classList.toggle("bg-warn", committed > cap);
        bar.classList.toggle("bg-primary-500", committed <= cap);
      }
      const meta = document.querySelector("[data-committed-meta]");
      if (meta) meta.textContent = `${tickets} tickets · team capacity ${cap} pt`;
    },

    // Moving into or out of a Done column changes server-rendered card state
    // (strikethrough ID, checkmark, hidden priority, closed_at) that the
    // optimistic DOM move can't mirror — re-render the board from the server.
    refreshIfDoneChanged(fromEl, toEl) {
      if (fromEl.dataset.isDone === "true" || toEl.dataset.isDone === "true") {
        document.body.dispatchEvent(new CustomEvent("boardUpdated"));
      }
    },
  };
}

// Show an informational banner above #backlog-ticket-list. Dismissed with X.
function showSprintWarning(message) {
  document.getElementById("sprint-warning")?.remove();
  const bar = document.createElement("div");
  bar.id = "sprint-warning";
  bar.className = "flex items-center gap-3 px-4 py-3 bg-base-200 border border-amber-700 rounded-lg text-sm text-amber-400 mb-3";
  bar.innerHTML = `
    <svg class="h-4 w-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
      <path stroke-linecap="round" stroke-linejoin="round" d="M12 9v3.75m-9.303 3.376c-.866 1.5.217 3.374 1.948 3.374h14.71c1.73 0 2.813-1.874 1.948-3.374L13.949 3.378c-.866-1.5-3.032-1.5-3.898 0L2.697 16.126zM12 15.75h.007v.008H12v-.008z"/>
    </svg>
    <span class="flex-1">${message}</span>
    <button class="text-amber-400/60 hover:text-amber-400 transition-colors" onclick="document.getElementById('sprint-warning').remove()">
      <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12"/></svg>
    </button>
  `;
  const list = document.getElementById("backlog-ticket-list");
  if (list) list.parentNode.insertBefore(bar, list);
}

// backlogList — wires the flat backlog ticket list for drag-to-reorder.
// Each ticket row must have data-ticket-id, data-position, data-ticket-column-id.
function backlogList() {
  return {
    sortable: null,
    sprintSortables: [],
    _swapHandler: null,

    init() {
      this.initSortables();
      this._swapHandler = (e) => {
        if (e.detail.target && e.detail.target.id === "backlog-ticket-list") {
          this.initSortables();
        }
      };
      document.addEventListener("htmx:afterSwap", this._swapHandler);
    },

    destroy() {
      if (this._swapHandler) {
        document.removeEventListener("htmx:afterSwap", this._swapHandler);
        this._swapHandler = null;
      }
      if (this.sortable) { this.sortable.destroy(); this.sortable = null; }
      this.sprintSortables.forEach((s) => { try { s.destroy(); } catch (_) {} });
      this.sprintSortables = [];
    },

    initSortables() {
      if (this.sortable) { this.sortable.destroy(); this.sortable = null; }
      this.sprintSortables.forEach((s) => { try { s.destroy(); } catch (_) {} });
      this.sprintSortables = [];

      document.querySelectorAll(".sprint-list").forEach((sprintEl) => {
        this.sprintSortables.push(Sortable.create(sprintEl, {
          group: "backlog-sprint",
          animation: 150,
          ghostClass: "opacity-30",
          dragClass: "shadow-2xl",
          handle: ".drag-handle",
          onEnd: (evt) => this.onDrop(evt),
        }));
      });

      const backlogEl = document.querySelector(".backlog-list");
      if (!backlogEl) return;
      this.sortable = Sortable.create(backlogEl, {
        group: "backlog-sprint",
        animation: 150,
        ghostClass: "opacity-30",
        dragClass: "shadow-2xl",
        handle: ".drag-handle",
        onEnd: (evt) => { this.renumberRanks(); this.onDrop(evt); },
      });
    },

    renumberRanks() {
      const list = document.querySelector(".backlog-list");
      if (!list) return;
      let rank = 0;
      // Only normal-mode rows carry .rank-label — compact rows do not, so this
      // iterates them in their post-drag DOM order and renumbers sequentially.
      list.querySelectorAll(".rank-label").forEach((lbl) => { lbl.textContent = ++rank; });
    },

    onDrop(evt) {
      const ticketEl = evt.item;
      const ticketID = ticketEl.dataset.ticketId;
      const fromSprint = evt.from.classList.contains("sprint-list");
      const toSprint = evt.to.classList.contains("sprint-list");

      if ((!fromSprint && toSprint) || (fromSprint && toSprint && evt.from !== evt.to)) {
        // Backlog (or another sprint) → sprint: place immediately, warn only if
        // the target sprint is active.
        const sprintID = evt.to.dataset.sprintId;
        const sprintStatus = evt.to.dataset.sprintStatus;
        const slot = neighbourPositions(evt.to, ticketEl, true);
        const { siblings, idx } = slot;
        const nextTick = idx < siblings.length - 1 ? siblings[idx + 1] : null;
        const prevTick = idx > 0 ? siblings[idx - 1] : null;
        const columnID = (nextTick || prevTick)?.dataset.ticketColumnId || evt.to.dataset.firstColumnId || "";
        const isActive = sprintStatus === "active";
        const params = dropParams({ sprint_id: sprintID, column_id: columnID }, slot);
        if (isActive) params.set("unplanned", "1");
        fetch(`/tickets/${ticketID}/sprint-place`, { method: "POST", body: params })
          .then((res) => {
            if (!res.ok) { console.error("sprint-place failed", res.status); return; }
            const pos = res.headers.get("X-New-Position");
            if (pos) ticketEl.dataset.position = pos;
            if (isActive) showSprintWarning("Sprint commitment is broken — the active sprint was modified.");
            document.body.dispatchEvent(new CustomEvent("boardUpdated"));
          });
      } else if (fromSprint && !toSprint) {
        // Sprint → backlog: unassign immediately, warn only if sprint was active.
        const sprintStatus = evt.from.dataset.sprintStatus;
        const isActive = sprintStatus === "active";
        const ticketColumnID = ticketEl.dataset.ticketColumnId;
        const slot = neighbourPositions(evt.to, ticketEl, true);
        fetch(`/tickets/${ticketID}/sprint`, {
          method: "POST",
          body: new URLSearchParams({ sprint_id: "" }),
        }).then((res) => {
          if (!res.ok) { console.error("sprint-unassign failed", res.status); return null; }
          return fetch(`/tickets/${ticketID}/move`, {
            method: "POST",
            body: dropParams({ column_id: ticketColumnID }, slot),
          });
        }).then((res) => {
          if (!res || !res.ok) { if (res) console.error("position failed", res.status); return; }
          const pos = res.headers.get("X-New-Position");
          if (pos) ticketEl.dataset.position = pos;
          if (isActive) showSprintWarning("Sprint commitment is broken — the active sprint was modified.");
          document.body.dispatchEvent(new CustomEvent("boardUpdated"));
        });
      } else {
        // Reorder within the same list, backlog or sprint.
        const ticketColumnID = ticketEl.dataset.ticketColumnId;
        const slot = neighbourPositions(evt.to, ticketEl, true);
        fetch(`/tickets/${ticketID}/move`, {
          method: "POST",
          body: dropParams({ column_id: ticketColumnID }, slot),
        }).then((res) => {
          if (!res.ok) { console.error("reorder failed", res.status); return; }
          const pos = res.headers.get("X-New-Position");
          if (pos) ticketEl.dataset.position = pos;
        });
      }
    },
  };
}

// columnList — reorders a board's columns in the workspace settings, by dragging
// or with the arrow keys on a row's handle. The whole order is saved at once;
// if it is refused, the rows go back and the panel shows the reason.
function columnList(boardID) {
  return {
    sortable: null,
    saved: [],

    init() {
      this.sortable = Sortable.create(this.$el, {
        animation: 150,
        ghostClass: "opacity-30",
        handle: ".drag-handle",
        onEnd: () => this.save(),
      });
      this.saved = this.sortable.toArray();
      const list = this.$el;
      list.addEventListener("htmx:responseError", (e) => {
        if (e.target === list) this.sortable.sort(this.saved);
      });
    },

    destroy() {
      this.sortable?.destroy();
    },

    move(handle, step) {
      const order = this.sortable.toArray();
      const from = order.indexOf(handle.closest("[data-id]").dataset.id);
      const to = from + step;
      if (to < 0 || to >= order.length) return;
      [order[from], order[to]] = [order[to], order[from]];
      this.sortable.sort(order, true);
      handle.focus();
      this.save();
    },

    save() {
      const order = this.sortable.toArray();
      if (order.join() === this.saved.join()) return;
      htmx.ajax("POST", `/boards/${boardID}/columns/order`, {
        source: this.sortable.el,
        swap: "none",
        values: { column_ids: order },
      });
    },
  };
}

// standup — the Daily Scrum round. The turns are the rows of the participant
// rail, read from the page so they can't drift from what is shown.
function standup(boardID) {
  return {
    current: -1, // the turn being taken; -1 before the start, turns().length after the last
    status: {}, // per turn: "spoken", "skipped" (absent, or nothing to say) or "passed" (later)
    passed: [], // turns that passed, in the order they come back
    history: [], // what k undoes: the turns left, with how they stood before
    startedAt: 0,
    now: 0,
    clock: null,

    turns() {
      return [...document.querySelectorAll("[data-speaker-row]")];
    },

    get started() { return this.startedAt > 0; },
    get finished() { return this.started && this.current >= this.turns().length; },

    // Time since the first turn began, as m:ss. It stops when the round does.
    get elapsed() {
      const s = Math.max(0, Math.floor((this.now - this.startedAt) / 1000));
      return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
    },

    select(idx) {
      const row = this.turns()[idx];
      if (!row) return;
      if (!this.started) this.startedAt = Date.now();
      this.runClock();
      this.current = idx;
      const id = row.dataset.assigneeId;
      const q = id === "unassigned" ? "unassigned=1" : `assignee_id=${id}`;
      htmx.ajax("GET", `/boards/${boardID}/daily/tickets?${q}`, { target: "#daily-speaker-panel", swap: "innerHTML" });
      row.scrollIntoView({ block: "nearest" });
    },

    runClock() {
      this.now = Date.now();
      if (!this.clock) this.clock = setInterval(() => { this.now = Date.now(); }, 1000);
    },

    finish() {
      this.now = Date.now();
      clearInterval(this.clock);
      this.clock = null;
      this.current = this.turns().length;
    },

    destroy() {
      clearInterval(this.clock);
    },

    isDone(idx) { return this.status[idx] === "spoken" || this.status[idx] === "skipped"; },

    count(status) { return Object.values(this.status).filter((v) => v === status).length; },

    get doneCount() { return this.count("spoken") + this.count("skipped"); },

    // Whose turn comes after this one: the next person below who hasn't had
    // one, then anyone further up who was jumped over, then those who passed.
    // -1 when nobody is left.
    upcoming() {
      const waiting = this.turns().map((_, i) => i).filter((i) => i !== this.current && !this.status[i]);
      const later = this.passed.filter((i) => i !== this.current);
      return waiting.find((i) => i > this.current) ?? waiting[0] ?? later[0] ?? -1;
    },

    leave(status) {
      const idx = this.current;
      this.history.push({ idx, status: this.status[idx], passed: [...this.passed] });
      if (!status) return;
      this.status[idx] = status;
      this.passed = this.passed.filter((i) => i !== idx);
      if (status === "passed") this.passed.push(idx);
    },

    endTurn(status) {
      if (this.finished) return;
      if (this.started) this.leave(status);
      const idx = this.upcoming();
      if (idx === -1) this.finish();
      else this.select(idx);
    },

    // j, Enter and the Next button: this person has spoken. Starts the round too.
    next() { this.endTurn("spoken"); },

    // p: come back to this person at the end of the round. With nobody else
    // left there is no later, so it stays put.
    pass() {
      if (this.started && !this.finished && this.upcoming() !== -1) this.endTurn("passed");
    },

    // s: this person is out for today. Done, without having spoken.
    skip() {
      if (this.started) this.endTurn("skipped");
    },

    // A click: go to that person without deciding anything about this one.
    pick(idx) {
      if (idx === this.current) return;
      if (this.started && !this.finished) this.leave();
      this.select(idx);
    },

    // k: back to the person before, as they were when their turn began.
    back() {
      const last = this.history.pop();
      if (last) {
        if (last.status) this.status[last.idx] = last.status;
        else delete this.status[last.idx];
        this.passed = last.passed;
        this.select(last.idx);
      } else if (this.current > 0) {
        this.select(this.current - 1);
      }
    },

    onKey(e) {
      if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
      if (this.ticketModal || this.newTicketModal || document.querySelector("dialog[open]")) return;
      const t = e.target;
      if (["INPUT", "TEXTAREA", "SELECT"].includes(t.tagName) || t.isContentEditable) return;
      if (e.key === "q") {
        const board = document.querySelector("[data-standup-end]");
        if (board) { e.preventDefault(); board.click(); }
        return;
      }
      const action = { j: "next", Enter: "next", k: "back", p: "pass", s: "skip" }[e.key];
      if (!action || !this.turns().length) return;
      // Enter on a focused button or link is for that button or link.
      if (e.key === "Enter" && t.closest("a, button")) return;
      e.preventDefault();
      if (!e.repeat) this[action]();
    },
  };
}

window.columnList = columnList;
window.standup = standup;
window.board = board;
window.backlogList = backlogList;
