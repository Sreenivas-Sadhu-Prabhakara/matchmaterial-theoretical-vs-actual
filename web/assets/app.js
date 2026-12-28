/* MatchMaterial: the local interface.
 *
 * Every rule lives in the Go package behind /api. This page reads the answers
 * and draws them; it does no arithmetic of its own on quantities, so there is
 * no second copy of the limits to drift from the tested one.
 *
 * Everything is built with createElement and textContent, never innerHTML:
 * an element name or a challan number is whatever the user typed. */
(function () {
  "use strict";

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
  }
  function byId(id) { return document.getElementById(id); }
  function clear(node) { while (node.firstChild) node.removeChild(node.firstChild); }
  function option(value, label) { var o = el("option", null, label); o.value = value; return o; }

  function flash(message, level) {
    var box = byId("flash");
    box.textContent = message || "";
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
    if (message) box.scrollIntoView({ block: "nearest" });
  }
  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); }

  function api(method, path, body, type) {
    var options = { method: method, headers: {} };
    if (body !== undefined) {
      options.headers["Content-Type"] = type || "application/json";
      options.body = type ? body : JSON.stringify(body);
    }
    return fetch(path, options).then(function (response) {
      return response.json().then(function (payload) {
        if (!response.ok) {
          var e = new Error((payload && payload.error) || ("the tool answered " + response.status));
          e.payload = payload;
          throw e;
        }
        return payload;
      }, function () { throw new Error("the tool answered " + response.status + " with something unreadable"); });
    });
  }

  /* quantities arrive as integers in thousandths of the unit */
  function fmtQ(q) {
    var neg = q < 0, v = Math.abs(q);
    var whole = Math.floor(v / 1000), frac = v % 1000;
    return (neg ? "-" : "") + whole.toLocaleString("en-US") + "." + String(frac).padStart(3, "0");
  }
  function unitLabel(u) { return u === "m3" ? "m³" : u; }
  function fmtU(q, u) { return fmtQ(q) + " " + unitLabel(u); }
  function pct(bp) { return (bp / 100).toFixed(2) + "%"; }

  var STATUS = {
    "over": ["Over the limit", "red"],
    "under": ["Less than expected", "amber"],
    "no-baseline": ["Issued with no baseline", "red"],
    "negative": ["Returns exceed issues", "red"],
    "within": ["Within limits", "green"],
    "so-far": ["Under the limit so far", "grey"],
    "nothing-issued": ["Nothing issued yet", "grey"],
    "no-allowance": ["No verdict: no allowance", "grey"]
  };
  var FLAGGED = { "over": 1, "under": 1, "no-baseline": 1, "negative": 1 };
  function chip(status) {
    var s = STATUS[status] || [status, "grey"];
    return el("span", "chip " + s[1], s[0]);
  }

  var state = null, report = null, book = null, materials = {}, correcting = null;
  var typed = {}; // allowance figures typed or filled but not yet saved

  function materialInfo(key) { return materials[key] || { label: key, unit: "", units: [] }; }
  function elementName(id) {
    var e = (state.elements || []).filter(function (x) { return x.id === id; })[0];
    return e ? e.name + " · " + e.floor : "";
  }

  /* ---------- tabs ---------- */
  var tabs = document.querySelectorAll("[data-tab]");
  function show(name) {
    tabs.forEach(function (t) {
      var on = t.getAttribute("data-tab") === name;
      t.setAttribute("aria-pressed", on ? "true" : "false");
      byId("panel-" + t.getAttribute("data-tab")).hidden = !on;
    });
    flash("");
    refresh().then(function () {
      if (name === "challans" && !correcting) {
        byId("en-date").max = state.today;
        if (!byId("en-date").value || byId("en-date").value > state.today) byId("en-date").value = state.today;
      }
    });
  }
  tabs.forEach(function (t) { t.addEventListener("click", function () { show(t.getAttribute("data-tab")); }); });

  /* ---------- loading ---------- */
  function refresh() {
    return Promise.all([api("GET", "api/state"), api("GET", "api/report"), api("GET", "api/book")]).then(function (r) {
      state = r[0]; report = r[1]; book = r[2];
      materials = {};
      state.materials.forEach(function (m) { materials[m.key] = m; });
      byId("data-file").textContent = state.dataFile;
      byId("data-path").textContent = "Data file: " + state.dataFile;
      drawReport(); drawElements(); fillSelects(); drawBook(); drawSettings();
    }).catch(fail);
  }

  /* ---------- tables that stack on a phone ---------- */
  function row(cells, className) {
    var tr = el("tr", className);
    cells.forEach(function (c) {
      var td = el("td", c.num ? "num" : null);
      td.setAttribute("data-label", c.label);
      var body = el("div", "cellbody"); // one box, so a phone's label grid keeps two columns
      if (c.node) body.appendChild(c.node); else body.textContent = c.text === undefined ? "" : c.text;
      if (c.sub) body.appendChild(el("span", "sub2", c.sub));
      td.appendChild(body);
      tr.appendChild(td);
    });
    return tr;
  }
  function verdictNode(status, why, extra) {
    var box = el("div");
    box.appendChild(chip(status));
    box.appendChild(el("span", "sub2", why));
    (extra || []).forEach(function (n) { if (n) box.appendChild(el("span", "sub2 warnline", n)); });
    return box;
  }

  function drawReport() {
    var only = byId("only-flagged").checked;
    byId("print-head").textContent = (state.project.name || "Site") + " · printed " + new Date().toLocaleString() + " · " +
      report.allowances.map(function (a) {
        return a.class + ": " + (a.set ? "wastage " + pct(a.allowance.wastageBP) + ", over " + pct(a.allowance.overBP) + ", under " + pct(a.allowance.underBP) + " (" + a.allowance.source + ")" : "NOT SET, no verdict");
      }).join(" · ");
    var blockers = byId("report-blockers");
    clear(blockers);
    var used = {};
    report.lines.forEach(function (l) { used[materialInfo(l.material).class] = true; });
    report.materials.forEach(function (m) { used[materialInfo(m.material).class] = true; });
    report.allowances.forEach(function (a) {
      if (used[a.class] && !a.set) {
        blockers.appendChild(el("p", "cycle-warn", "No allowance is set for " + a.class + ", so none of its rows has a verdict. Set it under Allowances & settings."));
      }
    });
    report.lookAlikes.forEach(function (s) { blockers.appendChild(el("p", "cycle-warn", "Look-alike names: " + s + ". If they are one element, its material is split across two rows.")); });

    var counts = byId("report-counts");
    clear(counts);
    [["over", "Over the limit", "red"], ["under", "Less than expected", "amber"], ["no-baseline", "No baseline", "red"], ["negative", "Returns exceed issues", "red"],
      ["within", "Within limits", "green"], ["so-far", "In progress", "grey"], ["nothing-issued", "Nothing issued", "grey"],
      ["no-allowance", "No verdict", "grey"]].forEach(function (c) {
      var n = (report.counts && report.counts[c[0]]) || 0;
      var box = el("div", "c " + c[2]);
      box.appendChild(el("div", "n", n));
      box.appendChild(el("div", "l", c[1]));
      counts.appendChild(box);
    });

    var mt = byId("t-materials").tBodies[0];
    clear(mt);
    var mats = report.materials.slice();
    if (report.steelTotal) mats.push(report.steelTotal);
    mats.forEach(function (m, i) {
      if (only && !FLAGGED[m.status] && !(m.notes || []).length) return;
      var noLimit = m.status === "no-allowance" || m.status === "no-baseline" || m.status === "negative";
      mt.appendChild(row([
        { label: "Material", text: m.label },
        { label: "Theoretical", text: fmtU(m.theory, m.unit), num: true },
        { label: "Upper limit", text: noLimit ? "—" : fmtU(m.upper, m.unit), num: true },
        { label: "Issued", text: fmtU(m.issued, m.unit), num: true, sub: m.unallocated ? fmtU(m.unallocated, m.unit) + " to no element" : null },
        { label: "Variance", text: fmtU(m.variance, m.unit), num: true },
        { label: "Received", text: fmtU(m.received, m.unit), num: true },
        { label: "Store should hold", text: fmtU(m.store, m.unit), num: true },
        { label: "Verdict", node: verdictNode(m.status, m.why, m.notes) }
      ], (report.steelTotal && i === mats.length - 1 ? "total " : "") + (FLAGGED[m.status] ? "flag" : "")));
    });
    byId("materials-empty").hidden = mats.length > 0;

    var ft = byId("t-floors").tBodies[0];
    clear(ft);
    report.floors.forEach(function (f) {
      if (only && !FLAGGED[f.status] && !f.flagged) return;
      var noLimit = f.status === "no-allowance" || f.status === "no-baseline" || f.status === "negative";
      ft.appendChild(row([
        { label: "Floor", text: f.floor, sub: f.elements + " element(s)" },
        { label: "Material", text: f.label },
        { label: "Theoretical", text: fmtU(f.theory, f.unit), num: true },
        { label: "Upper limit", text: noLimit ? "—" : fmtU(f.upper, f.unit), num: true },
        { label: "Issued", text: fmtU(f.issued, f.unit), num: true },
        { label: "Variance", text: fmtU(f.variance, f.unit), num: true },
        { label: "Verdict", node: verdictNode(f.status, f.why) }
      ], FLAGGED[f.status] ? "flag" : ""));
    });

    var lt = byId("t-lines").tBodies[0];
    clear(lt);
    report.lines.forEach(function (l) {
      if (only && !FLAGGED[l.status] && !l.stale) return;
      var noLimit = l.status === "no-allowance" || l.status === "no-baseline" || l.status === "negative";
      lt.appendChild(row([
        { label: "Element", text: l.element, sub: l.floor + (l.complete ? " · finished" : " · in progress") },
        { label: "Material", text: l.label },
        { label: "Theoretical", text: l.hasTheory ? fmtU(l.theory, l.unit) : "none", num: true, sub: l.basis || null },
        { label: "Limits", text: noLimit ? "—" : fmtQ(l.lower) + " to " + fmtU(l.upper, l.unit), num: true },
        { label: "Issued", text: fmtU(l.issued, l.unit), num: true },
        { label: "Variance", text: fmtU(l.variance, l.unit), num: true },
        { label: "Verdict", node: verdictNode(l.status, l.why, [l.stale]) }
      ], FLAGGED[l.status] ? "flag" : ""));
    });
  }
  byId("only-flagged").addEventListener("change", drawReport);
  byId("report-print").addEventListener("click", function () { window.print(); });

  /* ---------- elements and baselines ---------- */
  function drawElements() {
    var la = byId("lookalikes");
    clear(la);
    state.lookAlikes.forEach(function (s) { la.appendChild(el("p", "cycle-warn", "Look-alike names: " + s + ".")); });
    var tb = byId("t-elements").tBodies[0];
    clear(tb);
    state.elements.forEach(function (e) {
      var lines = state.theory.filter(function (t) { return t.element === e.id; }).map(function (t) {
        var info = materialInfo(t.material);
        return info.label + " " + fmtU(t.qty, info.unit);
      });
      var box = el("label", "check");
      var cb = el("input");
      cb.type = "checkbox";
      cb.checked = !!e.complete;
      cb.setAttribute("aria-label", "Finished: " + e.name + ", " + e.floor);
      cb.addEventListener("change", function () {
        api("PUT", "api/element", { id: e.id, name: e.name, floor: e.floor, complete: cb.checked })
          .then(function () { flash(e.name + (cb.checked ? " marked finished: it is now checked for shortfall too." : " marked in progress."), "ok"); return refresh(); })
          .catch(fail);
      });
      box.appendChild(cb);
      box.appendChild(document.createTextNode(" finished"));
      tb.appendChild(row([
        { label: "Floor", text: e.floor },
        { label: "Element", text: e.name },
        { label: "Baselines", text: lines.length ? lines.join("; ") : "none yet" },
        { label: "Finished?", node: box }
      ]));
    });
  }

  byId("el-add").addEventListener("click", function () {
    api("PUT", "api/element", { name: byId("el-name").value, floor: byId("el-floor").value, complete: false })
      .then(function (e) { byId("el-name").value = ""; flash("Added " + e.name + " on " + e.floor + ".", "ok"); return refresh(); })
      .catch(fail);
  });

  function fillElementSelect(select, withUnallocated) {
    var keep = select.value;
    clear(select);
    select.appendChild(option("__choose", state.elements.length ? "Choose an element" : "Add an element under Baselines first"));
    if (withUnallocated) select.appendChild(option("", "No element: general site use (unallocated)"));
    state.elements.forEach(function (e) { select.appendChild(option(e.id, e.name + " · " + e.floor)); });
    var ok = Array.prototype.some.call(select.options, function (o) { return o.value === keep; });
    select.value = ok ? keep : "__choose";
  }
  function fillMaterialSelect(select) {
    if (select.options.length) return;
    state.materials.forEach(function (m) { select.appendChild(option(m.key, m.label + " (" + unitLabel(m.unit) + ")")); });
  }
  function fillUnits(materialSelect, unitSelect) {
    var info = materialInfo(materialSelect.value);
    var keep = unitSelect.value;
    clear(unitSelect);
    info.units.forEach(function (u) {
      var label = u === "bag" ? (state.project.bagKg ? "bags of " + fmtQ(state.project.bagKg) + " kg" : "bags (set the bag mass first)") : u === "t" ? "tonnes" : unitLabel(u);
      unitSelect.appendChild(option(u, label));
    });
    if (info.units.indexOf(keep) >= 0) unitSelect.value = keep;
  }

  function fillSelects() {
    fillElementSelect(byId("th-element"), false);
    fillElementSelect(byId("dc-element"), false);
    fillElementSelect(byId("en-element"), true);
    fillMaterialSelect(byId("th-material"));
    fillMaterialSelect(byId("en-material"));
    fillUnits(byId("th-material"), byId("th-unit"));
    fillUnits(byId("en-material"), byId("en-unit"));
    showCurrentTheory();
    showDerive();
    showEntryNote();
  }

  function currentTheory(element, material) {
    return state.theory.filter(function (t) { return t.element === element && t.material === material; })[0];
  }
  function showCurrentTheory() {
    var cur = currentTheory(byId("th-element").value, byId("th-material").value);
    var info = materialInfo(byId("th-material").value);
    byId("th-current").textContent = cur
      ? "In force now: " + fmtU(cur.qty, info.unit) + " (" + cur.basis + "). Saving replaces it; the old figure stays in the book."
      : "No baseline is recorded for this element and material yet.";
    byId("th-reason-field").hidden = !cur;
  }
  ["th-element", "th-material"].forEach(function (id) {
    byId(id).addEventListener("change", function () {
      // a quantity typed for one material must not carry over to another
      if (id === "th-material") { byId("th-qty").value = ""; fillUnits(byId("th-material"), byId("th-unit")); }
      byId("th-reason").value = "";
      showCurrentTheory();
    });
  });
  byId("th-save").addEventListener("click", function () {
    if (byId("th-element").value === "__choose") { fail("Choose the element first."); return; }
    var cur = currentTheory(byId("th-element").value, byId("th-material").value);
    api("POST", "api/entry", {
      kind: "theory", element: byId("th-element").value, material: byId("th-material").value,
      quantity: byId("th-qty").value, unit: byId("th-unit").value, basis: byId("th-basis").value,
      supersedes: cur ? cur.seq : 0, reason: byId("th-reason").value
    }).then(function (e) {
      var info = materialInfo(e.material);
      flash("Saved entry #" + e.seq + ": " + info.label + " " + fmtU(e.qty, info.unit) + " for " + elementName(e.element) + (e.supersedes ? ", replacing entry #" + e.supersedes : "") + ".", "ok");
      byId("th-qty").value = ""; byId("th-reason").value = "";
      return refresh();
    }).catch(fail);
  });

  function showDerive() {
    var id = byId("dc-element").value;
    var conc = currentTheory(id, "concrete");
    var cem = currentTheory(id, "cement");
    byId("dc-preview").textContent = id === "__choose" ? "" : conc
      ? "Concrete baseline in force: " + fmtU(conc.qty, "m3") + ". Cement = that × the kg per m³ you type, rounded to the gram." + (cem ? " A cement baseline of " + fmtU(cem.qty, "kg") + " is in force and will be replaced." : "")
      : "This element has no concrete baseline yet. Record one first.";
    byId("dc-reason-field").hidden = !cem;
  }
  byId("dc-element").addEventListener("change", function () { byId("dc-kg").value = ""; byId("dc-reason").value = ""; showDerive(); });
  byId("dc-save").addEventListener("click", function () {
    if (byId("dc-element").value === "__choose") { fail("Choose the element first."); return; }
    api("POST", "api/derive-cement", { element: byId("dc-element").value, kgPerM3: byId("dc-kg").value, basis: byId("dc-basis").value, reason: byId("dc-reason").value })
      .then(function (e) { flash("Saved entry #" + e.seq + ": cement " + fmtU(e.qty, "kg") + " (" + e.entered + ").", "ok"); byId("dc-kg").value = ""; byId("dc-reason").value = ""; return refresh(); })
      .catch(fail);
  });

  /* ---------- import ---------- */
  var importText = null;
  byId("im-file").addEventListener("change", function () {
    importText = null;
    byId("im-apply").disabled = true;
    clear(byId("im-result"));
    var f = byId("im-file").files[0];
    if (!f) return;
    f.text().then(function (t) { importText = t; }).catch(fail);
  });
  byId("im-basis").addEventListener("input", function () { byId("im-apply").disabled = true; });
  function importLines(title, lines, showOld) {
    if (!lines.length) return null;
    var box = el("div", "imp");
    box.appendChild(el("h4", null, title + " (" + lines.length + ")"));
    var ul = el("ul");
    lines.forEach(function (l) {
      ul.appendChild(el("li", null, l.element + " · " + l.floor + " · " + l.label + ": " + (showOld ? fmtU(l.old, l.unit) + " → " : "") + fmtU(l.new, l.unit) + " (row " + l.rows.join(", ") + ")"));
    });
    box.appendChild(ul);
    return box;
  }
  function drawImport(res, applied) {
    var out = byId("im-result");
    clear(out);
    if (!res) return;
    if (res.errors && res.errors.length) {
      var bad = el("div", "cycle-warn");
      bad.appendChild(el("strong", null, "Nothing was imported. Fix these rows and check the file again:"));
      var ul = el("ul");
      res.errors.forEach(function (e) { ul.appendChild(el("li", null, e)); });
      bad.appendChild(ul);
      out.appendChild(bad);
      return;
    }
    out.appendChild(el("p", "hint", (applied ? "Imported. " : "Nothing is saved yet. ") + res.rows + " row(s) read."));
    if (res.newElements.length) out.appendChild(el("p", "cycle-warn", "New elements " + (applied ? "created" : "that will be created") + ": " + res.newElements.join("; ") + ". If any of these already exists under another spelling, fix the file first."));
    [importLines(applied ? "Added" : "Will be added", res.added, false),
      importLines(applied ? "Revised" : "Will replace the baseline in force", res.revised, true),
      importLines("Unchanged", res.unchanged, false)].forEach(function (n) { if (n) out.appendChild(n); });
    res.warnings.forEach(function (w) { out.appendChild(el("p", "hint", "Note: " + w)); });
  }
  function sendImport(dry) {
    if (importText === null) { fail("Choose a CSV file first."); return Promise.resolve(); }
    var q = "api/import?dry=" + (dry ? "1" : "0") + "&basis=" + encodeURIComponent(byId("im-basis").value);
    return api("POST", q, importText, "text/csv").then(function (res) {
      drawImport(res, !dry);
      byId("im-apply").disabled = !dry;
      if (!dry) { flash("Imported " + (res.added.length + res.revised.length) + " baseline(s).", "ok"); return refresh(); }
      flash("");
    }).catch(function (err) {
      byId("im-apply").disabled = true;
      if (err.payload && err.payload.result) drawImport(err.payload.result, false);
      fail(err);
    });
  }
  byId("im-preview").addEventListener("click", function () { sendImport(true); });
  byId("im-apply").addEventListener("click", function () { sendImport(false); });

  /* ---------- entries ---------- */
  var REF = { issue: ["Issue slip number", "Taken by"], receipt: ["Supplier's challan number (needed)", "Supplier"], "return": ["Return slip number", "Returned by"] };
  function showEntryNote() {
    var kind = byId("en-kind").value;
    byId("en-element-field").hidden = kind === "receipt";
    byId("en-ref-label").textContent = REF[kind][0];
    byId("en-party-label").textContent = REF[kind][1];
    var note = "";
    if (byId("en-unit").value === "bag") {
      note = state.project.bagKg ? "Saved in kg at " + fmtQ(state.project.bagKg) + " kg a bag." : "Set the mass of one cement bag under Allowances & settings, or enter kg.";
    }
    byId("en-unit-note").textContent = note;
  }
  byId("en-kind").addEventListener("change", showEntryNote);
  byId("en-unit").addEventListener("change", showEntryNote);
  byId("en-material").addEventListener("change", function () {
    byId("en-qty").value = "";
    fillUnits(byId("en-material"), byId("en-unit"));
    showEntryNote();
  });

  function stopCorrecting() {
    // the corrected entry's old date must not ride along into the next new entry
    if (correcting && state) byId("en-date").value = state.today;
    correcting = null;
    byId("en-correcting").hidden = true;
    byId("en-reason-field").hidden = true;
    byId("en-cancel-correct").hidden = true;
    byId("en-kind").disabled = false;
    byId("en-reason").value = "";
  }
  byId("en-cancel-correct").addEventListener("click", function () { stopCorrecting(); flash(""); });

  byId("en-save").addEventListener("click", function () {
    var kind = byId("en-kind").value;
    var element = kind === "receipt" ? "" : byId("en-element").value;
    if (element === "__choose") { fail("Choose the element, or \"No element\" for general site use."); return; }
    api("POST", "api/entry", {
      kind: kind, element: element, material: byId("en-material").value, quantity: byId("en-qty").value,
      unit: byId("en-unit").value, date: byId("en-date").value, ref: byId("en-ref").value, party: byId("en-party").value,
      supersedes: correcting || 0, reason: byId("en-reason").value
    }).then(function (e) {
      var info = materialInfo(e.material);
      var where = e.kind === "receipt" ? "received" : (e.element ? elementName(e.element) : "no element (unallocated)");
      flash("Saved entry #" + e.seq + ": " + e.kind + " of " + info.label + " " + fmtU(e.qty, info.unit) + ", " + where + (e.supersedes ? ", replacing entry #" + e.supersedes : "") + ".", "ok");
      byId("en-qty").value = ""; byId("en-ref").value = "";
      stopCorrecting();
      return refresh();
    }).catch(fail);
  });

  function startCorrecting(e) {
    show("challans");
    correcting = e.seq;
    var info = materialInfo(e.material);
    byId("en-kind").value = e.kind;
    byId("en-kind").disabled = true;
    byId("en-date").value = e.date;
    byId("en-material").value = e.material;
    fillUnits(byId("en-material"), byId("en-unit"));
    byId("en-unit").value = info.unit;
    byId("en-qty").value = (e.qty / 1000).toFixed(3);
    byId("en-element").value = e.kind === "receipt" ? "__choose" : e.element;
    byId("en-ref").value = e.ref || "";
    byId("en-party").value = e.party || "";
    byId("en-correcting").textContent = "Correcting entry #" + e.seq + ". Change what was wrong, say why, and save. Entry #" + e.seq + " stays in the book, marked as replaced.";
    byId("en-correcting").hidden = false;
    byId("en-reason-field").hidden = false;
    byId("en-cancel-correct").hidden = false;
    showEntryNote();
  }

  function voidEntry(e) {
    var reason = window.prompt("Cancel entry #" + e.seq + "? It stays in the book, marked cancelled. Why is it being cancelled?");
    if (reason === null) return;
    api("POST", "api/entry", { kind: "void", supersedes: e.seq, reason: reason })
      .then(function (v) { flash("Entry #" + e.seq + " cancelled by entry #" + v.seq + ".", "ok"); return refresh(); })
      .catch(fail);
  }

  var KIND = { theory: "Baseline", receipt: "Received", issue: "Issued", "return": "Returned", "void": "Cancellation", allowance: "Allowance" };
  function drawBook() {
    var tb = byId("t-book").tBodies[0];
    clear(tb);
    var gone = book.supersededBy || {};
    var entries = book.entries.slice().reverse();
    byId("book-empty").hidden = entries.length > 0;
    entries.forEach(function (e) {
      var info = materialInfo(e.material);
      var details = [];
      if (e.entered) details.push("as entered: " + e.entered);
      if (e.ref) details.push("ref " + e.ref);
      if (e.party) details.push(e.party);
      if (e.basis) details.push(e.basis);
      if (e.allowance) details.push(e.class + ": wastage " + pct(e.allowance.wastageBP) + ", over " + pct(e.allowance.overBP) + ", under " + pct(e.allowance.underBP) + "; " + e.allowance.source);
      if (e.supersedes) details.push((e.kind === "void" ? "cancels #" : "replaces #") + e.supersedes + ": " + e.reason);
      details.push("recorded " + new Date(e.recordedAt).toLocaleString());
      var replacedBy = gone[e.seq];
      var acts = el("div", "acts");
      if (!replacedBy && (e.kind === "receipt" || e.kind === "issue" || e.kind === "return")) {
        var c = el("button", null, "Correct");
        c.type = "button";
        c.setAttribute("aria-label", "Correct entry " + e.seq);
        c.addEventListener("click", function () { startCorrecting(e); });
        acts.appendChild(c);
      }
      if (!replacedBy && e.kind !== "void" && e.kind !== "allowance") {
        var v = el("button", "danger", "Cancel");
        v.type = "button";
        v.setAttribute("aria-label", "Cancel entry " + e.seq);
        v.addEventListener("click", function () { voidEntry(e); });
        acts.appendChild(v);
      }
      var kind = el("div");
      kind.appendChild(el("span", null, KIND[e.kind] || e.kind));
      if (replacedBy) kind.appendChild(el("span", "chip grey", (gone[e.seq] && book.entries[replacedBy - 1] && book.entries[replacedBy - 1].kind === "void" ? "cancelled by #" : "replaced by #") + replacedBy));
      var elementText = e.element ? elementName(e.element) : (e.kind === "issue" || e.kind === "return" ? "no element (unallocated)" : "");
      tb.appendChild(row([
        { label: "#", text: e.seq, num: true },
        { label: "Kind", node: kind },
        { label: "Date", text: e.date || "" },
        { label: "Element", text: elementText },
        { label: "Material", text: e.material ? info.label : "" },
        { label: "Quantity", text: e.kind === "void" || e.kind === "allowance" ? "" : fmtU(e.qty, info.unit), num: true },
        { label: "Details", text: details.join(" · ") },
        { label: "Actions", node: acts }
      ], replacedBy ? "gone" : ""));
    });
  }

  /* ---------- settings ---------- */
  function drawSettings() {
    var sel = byId("pr-select");
    if (!sel.options.length) {
      sel.appendChild(option("", "None: I will type my own figures"));
      state.presets.forEach(function (p) { sel.appendChild(option(p.id, p.label)); });
    }
    if (document.activeElement !== byId("pj-name")) byId("pj-name").value = state.project.name || "";
    if (document.activeElement !== byId("pj-bag")) byId("pj-bag").value = state.project.bagKg ? fmtQ(state.project.bagKg) : "";

    var box = byId("allowances");
    clear(box);
    state.allowances.forEach(function (a) {
      var c = a.class;
      var sheet = el("div", "sheet");
      sheet.appendChild(el("h3", null, c.charAt(0).toUpperCase() + c.slice(1) + (c === "steel" ? " (each diameter judged separately)" : "")));
      if (a.set) {
        sheet.appendChild(el("p", "where2", "In force since " + a.recordedAt + " (entry #" + a.seq + "): wastage " + pct(a.allowance.wastageBP) + ", over " + pct(a.allowance.overBP) + ", under " + pct(a.allowance.underBP) + ". Source: " + a.allowance.source));
        if (a.previous) sheet.appendChild(el("p", "notes", "It replaced: wastage " + pct(a.previous.wastageBP) + ", over " + pct(a.previous.overBP) + ", under " + pct(a.previous.underBP) + " (" + a.previous.source + ")."));
      } else {
        sheet.appendChild(el("p", "cycle-warn", "Not set. No " + c + " row gets a verdict until you save figures here."));
      }
      var grid = el("div", "row3");
      [["wastage", "Wastage added to design, %"], ["over", "Allowed over, %"], ["under", "Allowed under, %"]].forEach(function (f) {
        var field = el("div", "field");
        var id = "al-" + c + "-" + f[0];
        var label = el("label", null, f[1]);
        label.htmlFor = id;
        var wrap = el("div", "inp");
        var input = el("input");
        input.type = "text"; input.id = id; input.inputMode = "decimal"; input.autocomplete = "off";
        input.value = typed[id] !== undefined ? typed[id] : (a.set ? (a.allowance[f[0] + "BP"] / 100).toFixed(2) : "");
        input.addEventListener("input", function () { typed[id] = input.value; });
        wrap.appendChild(input);
        field.appendChild(label); field.appendChild(wrap);
        grid.appendChild(field);
      });
      sheet.appendChild(grid);
      var sf = el("div", "field");
      var sl = el("label", null, "Source of these figures");
      sl.htmlFor = "al-" + c + "-source";
      var sw = el("div", "inp");
      var si = el("input");
      si.type = "text"; si.id = "al-" + c + "-source"; si.maxLength = 300;
      si.placeholder = "e.g. our contract clause 12.4, or own estimate";
      si.value = typed[si.id] !== undefined ? typed[si.id] : (a.set ? a.allowance.source : "");
      si.addEventListener("input", function () { typed[si.id] = si.value; });
      sw.appendChild(si); sf.appendChild(sl); sf.appendChild(sw);
      sheet.appendChild(sf);
      var btn = el("button", "btn primary", "Save " + c + " allowance");
      btn.type = "button";
      btn.addEventListener("click", function () {
        api("POST", "api/allowance", {
          "class": c, wastage: byId("al-" + c + "-wastage").value, over: byId("al-" + c + "-over").value,
          under: byId("al-" + c + "-under").value, source: byId("al-" + c + "-source").value
        }).then(function (e) {
          ["wastage", "over", "under", "source"].forEach(function (k) { delete typed["al-" + c + "-" + k]; });
          flash("Saved the " + c + " allowance as entry #" + e.seq + ".", "ok");
          return refresh();
        }).catch(fail);
      });
      var br = el("div", "btnrow");
      br.appendChild(btn);
      sheet.appendChild(br);
      box.appendChild(sheet);
    });
  }

  byId("pr-fill").addEventListener("click", function () {
    var p = state.presets.filter(function (x) { return x.id === byId("pr-select").value; })[0];
    var note = byId("pr-note");
    if (!p) { note.hidden = true; fail("Choose a set of published figures first."); return; }
    Object.keys(p.values).forEach(function (c) {
      var a = p.values[c];
      var set = function (k, v) { byId("al-" + c + "-" + k).value = v; typed["al-" + c + "-" + k] = v; };
      set("wastage", (a.wastageBP / 100).toFixed(2));
      set("over", (a.overBP / 100).toFixed(2));
      set("under", (a.underBP / 100).toFixed(2));
      set("source", a.source);
    });
    clear(note);
    note.appendChild(el("span", null, "Filled in, not saved. " + p.note + " Source: " + p.source + " "));
    var a = el("a", null, "(the CPWD book)");
    a.href = p.url; a.rel = "noreferrer"; a.target = "_blank";
    note.appendChild(a);
    note.hidden = false;
    flash("Check each figure against your own contract, then save each material.", "ok");
  });

  byId("pj-save").addEventListener("click", function () {
    api("PUT", "api/project", { name: byId("pj-name").value, bagKg: byId("pj-bag").value })
      .then(function () { flash("Project saved.", "ok"); return refresh(); })
      .catch(fail);
  });

  refresh();
})();
