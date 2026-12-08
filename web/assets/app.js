/* FIFO/FEFO Batch & Expiry Inventory — the local interface.
 *
 * Every rule lives in the Go package behind /api: the picking order, the
 * statuses, the projection and the action list are all worked out there and
 * tested there. This file only draws the answers. Everything typed by the
 * owner goes into the page with textContent, never as markup. Money arrives
 * as integer minor units and is only ever formatted here, never computed. */
(function () {
  "use strict";

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
  }
  function clear(node) { while (node.firstChild) node.removeChild(node.firstChild); }
  function byId(id) { return document.getElementById(id); }

  function flash(message, level) {
    var box = byId("flash");
    box.textContent = message || "";
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
  }
  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); }

  function query(params) {
    var parts = [];
    Object.keys(params).forEach(function (k) {
      if (params[k] === undefined || params[k] === null || params[k] === "") return;
      parts.push(encodeURIComponent(k) + "=" + encodeURIComponent(params[k]));
    });
    return parts.length ? "?" + parts.join("&") : "";
  }

  function api(method, path, body) {
    var options = { method: method, headers: {} };
    if (body !== undefined) {
      options.headers["Content-Type"] = "application/json";
      options.body = JSON.stringify(body);
    }
    return fetch(path, options).then(function (response) {
      return response.json().then(function (payload) {
        if (!response.ok) throw new Error((payload && payload.error) || ("the tool returned " + response.status));
        return payload;
      });
    });
  }

  var state = null;

  function asOf() { return byId("asof").value || undefined; }

  /* Minor units are integers well inside the safe range, so whole/part
     split with integer arithmetic is exact. */
  function money(minor) {
    var cur = state && state.settings.currency === "PHP" ? "₱" : "₹";
    var locale = cur === "₱" ? "en-PH" : "en-IN";
    var neg = minor < 0;
    var abs = Math.abs(minor);
    var whole = Math.floor(abs / 100);
    var part = String(abs % 100).padStart(2, "0");
    return (neg ? "−" : "") + cur + whole.toLocaleString(locale) + "." + part;
  }

  function daysText(d) {
    if (d === null || d === undefined) return "no date";
    if (d < 0) return (-d) + (d === -1 ? " day past" : " days past");
    if (d === 0) return "last day today";
    return d + (d === 1 ? " day left" : " days left");
  }

  var STATUS = {
    "expired": ["red", "expired"], "past-best": ["red", "past best-before"], "hold": ["amber", "on hold"],
    "markdown": ["amber", "mark down"], "near": ["amber", "near expiry"], "ok": ["green", "in date"], "undated": ["", "undated"]
  };
  function chip(status) {
    var s = STATUS[status] || ["", status];
    return el("span", "chip " + s[0], s[1]);
  }

  function item(sku) {
    for (var i = 0; i < state.items.length; i++) if (state.items[i].sku === sku) return state.items[i];
    return null;
  }

  /* ---------- tabs ---------- */

  var tabs = document.querySelectorAll("[data-tab]");
  function showTab(name) {
    tabs.forEach(function (b) { b.setAttribute("aria-pressed", String(b.getAttribute("data-tab") === name)); });
    document.querySelectorAll(".panel").forEach(function (p) { p.hidden = p.id !== "panel-" + name; });
    if (name === "ledger") loadLedger();
  }
  tabs.forEach(function (b) { b.addEventListener("click", function () { flash(""); showTab(b.getAttribute("data-tab")); }); });

  /* ---------- load and draw ---------- */

  function load() {
    return api("GET", "api/state" + query({ asOf: asOf() })).then(function (s) {
      state = s;
      if (!byId("asof").value) byId("asof").value = s.asOf;
      byId("data-file").textContent = s.dataFile;
      byId("data-file-full").textContent = "Your stock register is the file " + s.dataFile + ". Back it up like any other business record.";
      byId("actions-csv").href = "api/actions.csv" + query({ asOf: s.asOf });
      byId("batches-csv").href = "api/batches.csv" + query({ asOf: s.asOf });
      drawToday(); drawStock(); drawItemSelects(); drawItems(); drawSettings();
    }).catch(fail);
  }

  function tile(cls, value, label) {
    var c = el("div", "c " + cls);
    c.appendChild(el("div", "n", value));
    c.appendChild(el("div", "l", label));
    return c;
  }

  var VERB = { "pull": "Take off the shelf", "mark-down": "Mark down now", "use-first": "Use first", "review-hold": "Decide on hold", "dead-stock": "Not moving" };

  function drawToday() {
    var ds = state.deadStock;
    var tiles = byId("dead-tiles");
    clear(tiles);
    tiles.appendChild(tile("red", money(ds.deadMinor), "Dead stock value"));
    tiles.appendChild(tile("red", money(ds.expiredMinor), "Past its date"));
    tiles.appendChild(tile("", money(ds.noMoveMinor), "Not moved in " + state.settings.deadStockDays + " days"));
    tiles.appendChild(tile("amber", money(ds.atRiskMinor), "At risk of dating"));
    tiles.appendChild(tile("", money(ds.writtenOffMinor), "Written off, last " + state.settings.usageWindowDays + " days"));
    tiles.appendChild(tile("green", money(ds.onHandMinor), "All stock on hand"));

    var body = byId("actions-body");
    clear(body);
    if (!state.actions.length) {
      body.appendChild(el("p", "empty", state.batches.length ? "Nothing to act on for this day. Every batch is in date and moving." : "No stock yet. Add an item, then receive a batch."));
    }
    state.actions.forEach(function (a) {
      var card = el("div", "act " + a.kind);
      var head = el("div", "head");
      head.appendChild(el("span", "verb", VERB[a.kind] + (a.percentOff ? " · " + a.percentOff + "% off" : "")));
      head.appendChild(el("span", "name", a.name));
      head.appendChild(el("span", "meta", a.qty + " " + a.unit + " · " + money(a.valueMinor) + " · batch " + a.batchId + (a.lot ? " / " + a.lot : "") + (a.location ? " · " + a.location : "") + " · " + daysText(a.daysLeft)));
      card.appendChild(head);
      card.appendChild(el("p", "why", a.why));
      var btns = el("div", "btns");
      if (a.kind === "pull" || a.kind === "review-hold") btns.appendChild(miniButton("Write off", "", function () { writeOff(batchById(a.batchId)); }));
      if (a.kind === "review-hold") btns.appendChild(miniButton("Release hold", "", function () { setHold(batchById(a.batchId), false); }));
      if (btns.firstChild) card.appendChild(btns);
      body.appendChild(card);
    });

    var dead = byId("dead-body");
    clear(dead);
    if (!ds.rows.length) { dead.appendChild(el("p", "empty", "No dead or at-risk stock on this day.")); return; }
    var t = el("table", "breakdown");
    t.appendChild(headRow(["Item", "Past its date", "Not moving", "At risk", "On hand"], [1, 2, 3, 4]));
    ds.rows.forEach(function (r) {
      var tr = el("tr");
      tr.appendChild(el("td", "", r.name));
      [r.expiredMinor, r.noMoveMinor, r.atRiskMinor, r.onHandMinor].forEach(function (v) { tr.appendChild(el("td", "num", money(v))); });
      t.appendChild(tr);
    });
    var wrap = el("div", "tablewrap");
    wrap.appendChild(t);
    dead.appendChild(wrap);
  }

  function headRow(labels, numeric) {
    var tr = el("tr");
    labels.forEach(function (l, i) { tr.appendChild(el("th", numeric && numeric.indexOf(i) >= 0 ? "num" : "", l)); });
    return tr;
  }

  function miniButton(label, cls, fn) {
    var b = el("button", "mini " + (cls || ""), label);
    b.type = "button";
    b.addEventListener("click", fn);
    return b;
  }

  function batchById(id) {
    for (var i = 0; i < state.batches.length; i++) if (state.batches[i].id === id) return state.batches[i];
    return null;
  }

  function drawStock() {
    var filter = byId("stock-filter");
    var keep = filter.value;
    clear(filter);
    var all = el("option", "", "All items"); all.value = ""; filter.appendChild(all);
    state.items.forEach(function (it) { var o = el("option", "", it.name + " (" + it.sku + ")"); o.value = it.sku; filter.appendChild(o); });
    filter.value = keep;

    var t = byId("stock-table");
    clear(t);
    var rows = state.batches.filter(function (b) { return !filter.value || b.sku === filter.value; });
    if (!rows.length) { var tr0 = el("tr"); tr0.appendChild(el("td", "empty", "No stock on hand.")); t.appendChild(tr0); return; }
    t.appendChild(headRow(["Batch", "Item", "Date on pack", "Status", "Rank", "On hand", "Value", "At risk", ""], [4, 5, 6, 7]));
    rows.forEach(function (b) {
      var tr = el("tr", b.status === "expired" || b.status === "past-best" ? "gone" : "");
      var c1 = el("td", "mono", b.id); c1.appendChild(el("span", "sub2", b.lot || "")); tr.appendChild(c1);
      var c2 = el("td", "", b.name); c2.appendChild(el("span", "sub2", [b.location, b.supplier].filter(Boolean).join(" · "))); tr.appendChild(c2);
      var c3 = el("td", "mono", b.expiry || "—");
      c3.appendChild(el("span", "sub2", (!b.expiry ? "" : b.mark === "best-before" ? "best before · " : "use by · ") + daysText(b.daysLeft) + (b.remainingPct >= 0 ? " · " + b.remainingPct + "% life left" : "")));
      tr.appendChild(c3);
      var c4 = el("td"); c4.appendChild(chip(b.status)); if (b.hold) c4.appendChild(el("span", "sub2", b.holdWhy)); tr.appendChild(c4);
      tr.appendChild(el("td", "num", b.rank || "—"));
      tr.appendChild(el("td", "num", b.onHand + " " + b.unit));
      tr.appendChild(el("td", "num", money(b.valueMinor)));
      tr.appendChild(el("td", "num", b.atRisk < 0 ? "no usage yet" : (b.atRisk ? b.atRisk + " · " + money(b.atRiskMinor) : "0")));
      var acts = el("td", "acts");
      acts.appendChild(miniButton(b.hold ? "Release" : "Hold", "", function () { setHold(b, !b.hold); }));
      acts.appendChild(document.createTextNode(" "));
      acts.appendChild(miniButton("Write off", "danger", function () { writeOff(b); }));
      if (b.onHand === b.qtyIn) {
        acts.appendChild(document.createTextNode(" "));
        acts.appendChild(miniButton("Delete", "danger", function () { deleteBatch(b); }));
      }
      tr.appendChild(acts);
      t.appendChild(tr);
    });
  }
  byId("stock-filter").addEventListener("change", drawStock);

  function drawItemSelects() {
    ["pick-sku", "r-sku"].forEach(function (id) {
      var sel = byId(id);
      var keep = sel.value;
      clear(sel);
      state.items.forEach(function (it) { var o = el("option", "", it.name + " (" + it.sku + ")"); o.value = it.sku; sel.appendChild(o); });
      if (keep && item(keep)) sel.value = keep;
    });
    unitHints();
  }
  function unitHints() {
    var p = item(byId("pick-sku").value), r = item(byId("r-sku").value);
    byId("pick-unit").textContent = p ? "in " + p.unit : "";
    byId("r-unit").textContent = r ? "in " + r.unit : "";
    byId("r-cur").textContent = state.settings.currency === "PHP" ? "₱, for the whole batch" : "₹, for the whole batch";
  }
  byId("pick-sku").addEventListener("change", unitHints);
  byId("r-sku").addEventListener("change", unitHints);

  function drawItems() {
    var t = byId("items-table");
    clear(t);
    if (!state.items.length) { var tr0 = el("tr"); tr0.appendChild(el("td", "empty", "No items yet. Add the first one above.")); t.appendChild(tr0); return; }
    t.appendChild(headRow(["SKU", "Name", "Unit", "Order", "Date mark", "Near-expiry", "Shelf life", ""]));
    state.items.forEach(function (it) {
      var tr = el("tr");
      tr.appendChild(el("td", "mono", it.sku));
      tr.appendChild(el("td", "", it.name));
      tr.appendChild(el("td", "", it.unit));
      tr.appendChild(el("td", "mono", it.policy.toUpperCase()));
      tr.appendChild(el("td", "", it.mark === "best-before" ? "best before" : "use by"));
      tr.appendChild(el("td", "", it.nearDays ? it.nearDays + " days" : "default (" + state.settings.nearDays + ")"));
      tr.appendChild(el("td", "", it.shelfLifeDays ? it.shelfLifeDays + " days" : "—"));
      var acts = el("td", "acts");
      acts.appendChild(miniButton("Edit", "", function () {
        byId("i-sku").value = it.sku; byId("i-name").value = it.name; byId("i-unit").value = it.unit;
        byId("i-policy").value = it.policy; byId("i-mark").value = it.mark;
        byId("i-near").value = it.nearDays; byId("i-shelf").value = it.shelfLifeDays;
        byId("i-name").focus();
      }));
      acts.appendChild(document.createTextNode(" "));
      acts.appendChild(miniButton("Delete", "danger", function () {
        if (!window.confirm("Delete the item " + it.sku + "? Its ledger history stays.")) return;
        api("DELETE", "api/item" + query({ sku: it.sku })).then(function () { flash("Deleted " + it.sku + ".", "ok"); return load(); }).catch(fail);
      }));
      tr.appendChild(acts);
      t.appendChild(tr);
    });
  }

  function drawSettings() {
    var s = state.settings;
    byId("s-business").value = s.business || "";
    byId("s-currency").value = s.currency;
    byId("s-near").value = s.nearDays;
    byId("s-window").value = s.usageWindowDays;
    byId("s-dead").value = s.deadStockDays;
    byId("s-dispatch").value = s.dispatchMinPercent;
    byId("s-allowbb").checked = s.allowPastBestBefore;
    byId("s-ladder").value = s.ladder.map(function (r) { return r.withinDays + ", " + r.percentOff; }).join("\n");
  }

  function loadLedger() {
    api("GET", "api/movements").then(function (moves) {
      var t = byId("ledger-table");
      clear(t);
      if (!moves.length) { var tr0 = el("tr"); tr0.appendChild(el("td", "empty", "No movements yet.")); t.appendChild(tr0); return; }
      t.appendChild(headRow(["#", "Date", "Kind", "SKU", "Batch", "Qty", "Value", "Reason"], [5, 6]));
      moves.forEach(function (m) {
        var tr = el("tr");
        tr.appendChild(el("td", "mono", m.seq));
        tr.appendChild(el("td", "mono", m.date));
        tr.appendChild(el("td", "", m.kind + (m.outOfOrder ? " (out of order)" : "")));
        tr.appendChild(el("td", "mono", m.sku));
        tr.appendChild(el("td", "mono", m.batchId));
        tr.appendChild(el("td", "num", m.qty));
        tr.appendChild(el("td", "num", money(m.valueMinor)));
        tr.appendChild(el("td", "", m.reason || ""));
        t.appendChild(tr);
      });
    }).catch(fail);
  }

  /* ---------- the row-action dialog ---------- */

  function ask(opts) {
    var dlg = byId("dlg");
    byId("dlg-title").textContent = opts.title;
    byId("dlg-hint").textContent = opts.hint || "";
    byId("dlg-qty-row").hidden = !opts.qty;
    byId("dlg-qty").value = opts.qty || "";
    byId("dlg-qty").max = opts.qty || "";
    byId("dlg-reason-label").textContent = opts.reasonLabel || "Reason";
    byId("dlg-reason").value = opts.reason || "";
    return new Promise(function (resolve) {
      dlg.addEventListener("close", function onClose() {
        dlg.removeEventListener("close", onClose);
        if (dlg.returnValue !== "ok") return resolve(null);
        resolve({ qty: parseInt(byId("dlg-qty").value, 10), reason: byId("dlg-reason").value });
      });
      dlg.returnValue = "";
      dlg.showModal();
      (opts.qty ? byId("dlg-qty") : byId("dlg-reason")).focus();
    });
  }

  function writeOff(b) {
    if (!b) return;
    ask({ title: "Write off from " + b.id, hint: b.name + " · " + b.onHand + " " + b.unit + " on hand", qty: b.onHand,
      reason: b.status === "expired" || b.status === "past-best" ? "past its date" : "", reasonLabel: "Why — expired, spoiled, damaged" })
      .then(function (r) {
        if (!r) return;
        return api("POST", "api/writeoff", { batchId: b.id, qty: r.qty, date: asOf(), reason: r.reason })
          .then(function (m) { flash("Wrote off " + m.qty + " " + b.unit + " (" + money(m.valueMinor) + ") from " + b.id + ".", "ok"); return load(); });
      }).catch(fail);
  }

  function setHold(b, hold) {
    if (!b) return;
    var go = hold ? ask({ title: "Put " + b.id + " on hold", hint: "Held stock is never picked until it is released.", reasonLabel: "Why — recall, damaged seal, temperature" })
      : Promise.resolve({ reason: "" });
    go.then(function (r) {
      if (!r) return;
      return api("PUT", "api/hold", { batchId: b.id, hold: hold, reason: r.reason })
        .then(function () { flash((hold ? "Held " : "Released ") + b.id + ".", "ok"); return load(); });
    }).catch(fail);
  }

  function deleteBatch(b) {
    if (!window.confirm("Delete batch " + b.id + "? Only do this for a batch booked in by mistake.")) return;
    api("DELETE", "api/batch" + query({ id: b.id })).then(function () { flash("Deleted " + b.id + ".", "ok"); return load(); }).catch(fail);
  }

  /* ---------- forms ---------- */

  function intOf(id) { var v = parseInt(byId(id).value, 10); return isNaN(v) ? 0 : v; }

  var lastPick = null;
  byId("pick-form").addEventListener("submit", function (e) {
    e.preventDefault();
    var req = { sku: byId("pick-sku").value, qty: byId("pick-qty").value, purpose: byId("pick-purpose").value, asOf: asOf() };
    api("GET", "api/pick" + query(req)).then(function (plan) { lastPick = plan; drawPick(plan); flash(""); }).catch(fail);
  });

  function drawPick(plan) {
    var body = byId("pick-body");
    clear(body);
    body.appendChild(el("h3", "sub", "Take " + plan.qty + " " + plan.unit + " of " + plan.name + " in " + plan.policy.toUpperCase() + " order"));
    plan.lines.forEach(function (l, i) {
      var row = el("div", "plan-line");
      row.appendChild(el("span", "n", i + 1));
      var what = el("span", "", "Batch " + l.batchId + (l.lot ? " / " + l.lot : ""));
      what.appendChild(el("span", "sub2", (l.expiry ? l.mark + " " + l.expiry + " · " + daysText(l.daysLeft) : "undated") + (l.location ? " · " + l.location : "")));
      row.appendChild(what);
      row.appendChild(el("span", "q", l.qty + " " + plan.unit));
      body.appendChild(row);
    });
    if (plan.short > 0) body.appendChild(el("p", "note", "Short by " + plan.short + " " + plan.unit + ": there is not enough usable stock. Nothing will be issued until the whole quantity is there."));
    if (plan.skipped.length) {
      var ul = el("ul", "skips");
      plan.skipped.forEach(function (s) { ul.appendChild(el("li", "", "Stepped over " + s.batchId + (s.lot ? " / " + s.lot : "") + " (" + s.onHand + " " + plan.unit + "): " + s.reason)); });
      body.appendChild(ul);
    }
    var row = el("div", "btnrow");
    var go = el("button", "btn primary", "Issue as planned");
    go.type = "button";
    go.disabled = plan.short > 0 || !plan.lines.length;
    go.addEventListener("click", function () { issue({}); });
    row.appendChild(go);
    body.appendChild(row);

    // Choosing a batch by hand: only usable ones are offered; the server
    // decides whether it is out of order and refuses it without a reason.
    var usable = state.batches.filter(function (b) { return b.sku === plan.sku && b.rank > 0; });
    if (usable.length < 2) return;
    body.appendChild(el("h3", "sub", "Or issue from a batch you choose"));
    var alt = el("div", "row3");
    var f1 = el("div", "field"), l1 = el("label", "", "Batch"), sel = el("select");
    sel.id = "alt-batch"; l1.htmlFor = "alt-batch";
    usable.forEach(function (b) { var o = el("option", "", b.id + (b.lot ? " / " + b.lot : "") + " · " + (b.expiry || "undated") + " · " + b.onHand + " " + b.unit); o.value = b.id; sel.appendChild(o); });
    f1.appendChild(l1); f1.appendChild(sel);
    var f2 = el("div", "field"), l2 = el("label", "", "Reason, if it is out of order"), inp = el("input");
    inp.id = "alt-reason"; inp.type = "text"; inp.maxLength = 200; l2.htmlFor = "alt-reason";
    var wrap = el("div", "inp"); wrap.appendChild(inp);
    f2.appendChild(l2); f2.appendChild(wrap);
    var f3 = el("div", "field"), l3 = el("label", "", "\u00a0"), btn = el("button", "btn ghost", "Issue from this batch");
    btn.type = "button";
    btn.addEventListener("click", function () { issue({ batchId: sel.value, override: inp.value }); });
    f3.appendChild(l3); f3.appendChild(btn);
    alt.appendChild(f1); alt.appendChild(f2); alt.appendChild(f3);
    body.appendChild(alt);
  }

  function issue(extra) {
    if (!lastPick) return;
    var req = { sku: lastPick.sku, qty: lastPick.qty, purpose: byId("pick-purpose").value, date: asOf() };
    Object.keys(extra).forEach(function (k) { req[k] = extra[k]; });
    api("POST", "api/issue", req).then(function (moves) {
      var total = moves.reduce(function (s, m) { return s + m.valueMinor; }, 0);
      flash("Issued " + lastPick.qty + " " + lastPick.unit + " from " + moves.map(function (m) { return m.batchId; }).join(", ") + " · " + money(total) + ".", "ok");
      clear(byId("pick-body"));
      lastPick = null;
      return load();
    }).catch(fail);
  }

  byId("receive-form").addEventListener("submit", function (e) {
    e.preventDefault();
    var req = {
      sku: byId("r-sku").value, lot: byId("r-lot").value, supplier: byId("r-supplier").value, location: byId("r-location").value,
      mfg: byId("r-mfg").value, expiry: byId("r-expiry").value, mark: byId("r-mark").value, received: byId("r-received").value || asOf() || "",
      qty: intOf("r-qty"), cost: byId("r-cost").value
    };
    api("POST", "api/receive", req).then(function (b) {
      flash("Booked in " + b.id + ": " + b.qtyIn + " of " + b.sku + (b.expiry ? ", " + b.mark + " " + b.expiry : "") + ".", "ok");
      ["r-lot", "r-mfg", "r-expiry", "r-qty", "r-cost"].forEach(function (id) { byId(id).value = ""; });
      return load();
    }).catch(fail);
  });

  byId("item-form").addEventListener("submit", function (e) {
    e.preventDefault();
    var req = { sku: byId("i-sku").value, name: byId("i-name").value, unit: byId("i-unit").value, policy: byId("i-policy").value,
      mark: byId("i-mark").value, nearDays: intOf("i-near"), shelfLifeDays: intOf("i-shelf") };
    api("PUT", "api/item", req).then(function (it) { flash("Saved " + it.sku + ".", "ok"); byId("item-form").reset(); return load(); }).catch(fail);
  });

  byId("settings-form").addEventListener("submit", function (e) {
    e.preventDefault();
    var ladder = [];
    var bad = null;
    byId("s-ladder").value.split("\n").forEach(function (line) {
      if (!line.trim()) return;
      var parts = line.split(",");
      var days = parseInt(parts[0], 10), pct = parseInt(parts[1], 10);
      if (parts.length !== 2 || isNaN(days) || isNaN(pct)) bad = line; else ladder.push({ withinDays: days, percentOff: pct });
    });
    if (bad) { fail(new Error("Each ladder line is days, per cent — this one is not: " + bad)); return; }
    var req = { business: byId("s-business").value, currency: byId("s-currency").value, nearDays: intOf("s-near"), ladder: ladder,
      usageWindowDays: intOf("s-window"), deadStockDays: intOf("s-dead"), dispatchMinPercent: intOf("s-dispatch"), allowPastBestBefore: byId("s-allowbb").checked };
    api("PUT", "api/settings", req).then(function () { flash("Settings saved.", "ok"); return load(); }).catch(fail);
  });

  byId("asof").addEventListener("change", function () { flash(""); load(); });
  byId("asof-today").addEventListener("click", function () { byId("asof").value = ""; load(); });
  byId("actions-print").addEventListener("click", function () { window.print(); });

  load();
})();
