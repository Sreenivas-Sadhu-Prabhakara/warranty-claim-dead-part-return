/* Warranty Claim & Dead-Part Return Reconciler — the local interface.
 *
 * Every rule lives in the Go package behind /api: the reconciliation, the
 * ageing and GST limits, the money parsing. This file reads the answers and
 * draws them, and works nothing out for itself, so there is no second copy of
 * any rule to drift out of step with the one that is tested.
 *
 * Everything is built with createElement and textContent, never innerHTML: a
 * job reference, an OEM name or a note is whatever the operator typed, and it
 * goes into the page as text and never as markup. Money is sent to the server
 * as the string the operator typed (or a string this file formats), and the
 * server's single parser turns it into exact minor units — this file never does
 * money arithmetic. */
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
    box.textContent = message;
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
  }
  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); }

  function query(params) {
    var parts = [];
    Object.keys(params).forEach(function (k) {
      var v = params[k];
      if (v === undefined || v === null || v === "") return;
      parts.push(encodeURIComponent(k) + "=" + encodeURIComponent(v));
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
      var type = response.headers.get("Content-Type") || "";
      if (type.indexOf("application/json") < 0) {
        if (!response.ok) throw new Error("the tool returned " + response.status);
        return response.text();
      }
      return response.json().then(function (payload) {
        if (!response.ok) throw new Error((payload && payload.error) || ("the tool returned " + response.status));
        return payload;
      });
    });
  }

  // money renders integer minor units as a grouped string that the server's
  // own parser accepts again — the round trip a pre-filled form depends on.
  function money(minor) {
    minor = Number(minor) || 0;
    var neg = minor < 0;
    minor = Math.abs(minor);
    var major = Math.floor(minor / 100), cents = minor % 100;
    var s = String(major).replace(/\B(?=(\d{3})+(?!\d))/g, ",");
    return (neg ? "-" : "") + s + "." + (cents < 10 ? "0" : "") + cents;
  }
  function amount(cur, minor) { return (cur ? cur + " " : "") + money(minor); }

  var state = null, worklist = null;

  function asOf() { return byId("asof").value || undefined; }

  /* ---------- tabs ---------- */

  var tabs = Array.prototype.slice.call(document.querySelectorAll("[data-tab]"));
  function show(name) {
    tabs.forEach(function (b) {
      var on = b.getAttribute("data-tab") === name;
      b.setAttribute("aria-pressed", on ? "true" : "false");
      var panel = byId("panel-" + b.getAttribute("data-tab"));
      if (panel) panel.hidden = !on;
    });
    flash("");
    if (name === "ledger") loadLedger();
  }
  tabs.forEach(function (b) { b.addEventListener("click", function () { show(b.getAttribute("data-tab")); }); });

  /* ---------- status + flags ---------- */

  var statusColour = {
    "rejected": "red", "no-job": "red", "short-paid": "red",
    "ageing": "amber", "unsubmitted": "amber", "awaiting": "amber", "overpaid": "amber",
    "settled": "green"
  };
  var statusLabel = {
    "rejected": "rejected", "no-job": "no repair logged", "short-paid": "short-paid",
    "ageing": "ageing", "unsubmitted": "unclaimed", "awaiting": "awaiting", "overpaid": "overpaid",
    "settled": "settled"
  };
  var partLabel = {
    "not-returnable": "no core to return", "pending": "core not returned",
    "dispatched": "core dispatched, not acknowledged", "acknowledged": "core acknowledged"
  };
  var flagColour = { "risk": "red", "warn": "amber", "info": "" };

  function chip(colour, label) { return el("span", "chip " + colour, label); }

  function flagList(flags) {
    var list = el("ul", "reasons");
    flags.forEach(function (f) {
      var item = el("li", flagColour[f.level] ? "lv-" + flagColour[f.level] : null);
      item.appendChild(el("span", "what", f.text));
      var where = el("span", "where");
      where.appendChild(el("span", "basis " + (f.level === "info" ? "convention" : "statute"), f.basis));
      item.appendChild(where);
      list.appendChild(item);
    });
    return list;
  }

  /* ---------- worklist ---------- */

  function drawSummary(summary) {
    var host = byId("summary-counts");
    clear(host);
    var c = summary.counts || {};
    [
      ["On worklist", summary.onWorklist, summary.onWorklist ? "red" : "green"],
      ["Unclaimed", c.unsubmitted || 0, "amber"],
      ["Awaiting", c.awaiting || 0, "amber"],
      ["Ageing", c.ageing || 0, "amber"],
      ["Short-paid", c["short-paid"] || 0, "red"],
      ["Rejected", c.rejected || 0, "red"],
      ["Cores owed", summary.coresPending || 0, "red"],
      ["GST limit passed", summary.gstPassed || 0, "red"],
      ["Settled", c.settled || 0, "green"]
    ].forEach(function (row) {
      var card = el("div", "c " + row[2]);
      card.appendChild(el("div", "n", row[1]));
      card.appendChild(el("div", "l", row[0]));
      host.appendChild(card);
    });

    var totals = byId("totals");
    clear(totals);
    (summary.totals || []).forEach(function (t) {
      var p = el("p", "totalline");
      p.appendChild(el("strong", null, t.currency));
      p.appendChild(document.createTextNode(
        " — claimed " + money(t.claimed) + " · settled " + money(t.settled) + " · "));
      p.appendChild(el("span", "atrisk", "at risk " + money(t.atRisk)));
      totals.appendChild(p);
    });
  }

  function jobCard(r) {
    var card = el("div", "step " + (statusColour[r.status] === "red" ? "late" : statusColour[r.status] === "amber" ? "" : "ok"));
    var head = el("div", "head");
    head.appendChild(chip(statusColour[r.status] || "", statusLabel[r.status] || r.status));
    head.appendChild(el("span", "name", r.jobRef));
    if (r.oem) head.appendChild(el("span", "order", r.oem + (r.model ? " · " + r.model : "")));
    card.appendChild(head);

    var dl = el("dl");
    function pair(term, value, cls) {
      var wrap = el("div");
      wrap.appendChild(el("dt", null, term));
      wrap.appendChild(el("dd", cls || null, value));
      dl.appendChild(wrap);
    }
    pair("Claimed", amount(r.currency, r.claimed));
    pair("Settled", amount(r.currency, r.settled));
    pair("At risk", amount(r.currency, r.atRisk), r.atRisk > 0 ? "late" : null);
    if (r.claimId) pair("Claim ID", r.claimId);
    if (!r.submittedOn && r.status !== "no-job") pair("Submitted", "not yet");
    else if (r.submittedOn) pair("Submitted", r.submittedOn + " (" + r.ageDays + "d)");
    if (r.result) pair("Result", r.result + (r.settledOn ? " " + r.settledOn : ""));
    if (r.partReturnable) pair("Core", partLabel[r.partStatus] || r.partStatus);
    if (r.gst && r.gst.applies) pair("GST limit", r.gst.deadline + (r.gst.passed ? " (passed)" : " (" + r.gst.daysLeft + "d)"), r.gst.passed ? "late" : r.gst.daysLeft <= 60 ? "soon" : null);
    card.appendChild(dl);

    if (r.flags && r.flags.length) card.appendChild(flagList(r.flags));
    return card;
  }

  function drawWorklist() {
    var summary = worklist.summary;
    drawSummary(summary);
    var host = byId("worklist-body");
    clear(host);
    var rows = (worklist.rows || []).filter(function (r) { return r.onWorklist; });
    var empty = byId("worklist-empty");
    if (!worklist.rows.length) {
      empty.textContent = "No jobs on the ledger yet. Start with Log a repair.";
      empty.hidden = false;
      return;
    }
    if (!rows.length) {
      empty.textContent = "Nothing outstanding in this ledger as of " + worklist.asOf +
        ". Every logged job is settled and every core is accounted for. This is only the jobs you have entered.";
      empty.hidden = false;
      return;
    }
    empty.hidden = true;
    rows.forEach(function (r) { host.appendChild(jobCard(r)); });
  }

  function loadWorklist() {
    return api("GET", "api/worklist" + query({ asOf: asOf() })).then(function (wl) {
      worklist = wl;
      byId("worklist-export").setAttribute("href", "api/worklist.csv" + query({ asOf: asOf() }));
      drawWorklist();
      drawJobs();
    });
  }

  /* ---------- all jobs table ---------- */

  function drawJobs() {
    var body = byId("jobs-table").querySelector("tbody");
    clear(body);
    var rows = worklist.rows || [];
    byId("jobs-empty").hidden = rows.length > 0;
    var cols = ["Status", "Job", "OEM", "Claimed", "Settled", "At risk", "Core", "Claim ID"];
    rows.forEach(function (r) {
      var tr = el("tr", r.atRisk > 0 ? "gone" : null);
      function cell(i, node, cls) {
        var td = el("td", cls || null);
        td.setAttribute("data-label", cols[i]); // used to stack on a phone
        td.appendChild(node);
        tr.appendChild(td);
      }
      cell(0, chip(statusColour[r.status] || "", statusLabel[r.status] || r.status));
      var name = el("span"); name.appendChild(el("strong", null, r.jobRef));
      if (r.model) name.appendChild(el("span", "sub2", r.model));
      cell(1, name);
      cell(2, document.createTextNode(r.oem || "—"), "auth");
      cell(3, document.createTextNode(amount(r.currency, r.claimed)), "num mono");
      cell(4, document.createTextNode(amount(r.currency, r.settled)), "num mono");
      cell(5, document.createTextNode(money(r.atRisk)), r.atRisk > 0 ? "num mono neg" : "num mono");
      cell(6, document.createTextNode(r.partReturnable ? (partLabel[r.partStatus] || r.partStatus) : "—"));
      cell(7, document.createTextNode(r.claimId || "—"), "mono");
      body.appendChild(tr);
    });
  }

  /* ---------- log a repair ---------- */

  function resetRepair() {
    byId("r-supersedes").value = "";
    byId("repair-heading").textContent = "Log an in-warranty repair";
    byId("r-submit").textContent = "Log this repair";
  }

  byId("r-returnable").addEventListener("change", function () {
    byId("r-partdesc-field").hidden = !byId("r-returnable").checked;
  });

  byId("repair-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    var body = {
      jobRef: byId("r-jobref").value.trim(),
      oem: byId("r-oem").value, model: byId("r-model").value, serial: byId("r-serial").value,
      defect: byId("r-defect").value, repairedOn: byId("r-repaired").value,
      currency: byId("r-currency").value.trim() || state.params.defaultCurrency,
      taxRegime: byId("r-regime").value,
      labour: byId("r-labour").value.trim() || "0",
      parts: byId("r-parts").value.trim() || "0",
      partReturnable: byId("r-returnable").checked,
      partDesc: byId("r-partdesc").value,
      note: byId("r-note").value
    };
    var sup = byId("r-supersedes").value;
    if (sup !== "") body.supersedes = Number(sup);
    api("POST", "api/job", body).then(function (saved) {
      flash("Logged " + saved.jobRef + ".", "ok");
      byId("repair-form").reset();
      resetRepair();
      return loadWorklist().then(function () { loadJobSelect(); });
    }).catch(fail);
  });
  byId("repair-form").addEventListener("reset", function () { window.setTimeout(resetRepair, 0); byId("r-partdesc-field").hidden = true; });

  /* ---------- record an event ---------- */

  function showEventGroup() {
    var type = byId("e-type").value;
    Array.prototype.slice.call(document.querySelectorAll(".evgroup")).forEach(function (g) {
      g.hidden = g.getAttribute("data-for") !== type;
    });
  }
  byId("e-type").addEventListener("change", showEventGroup);

  function resetEvent() {
    byId("e-supersedes").value = "";
    byId("event-heading").textContent = "Record what happened to a claim";
    byId("e-submit").textContent = "Record it";
  }

  var eventEndpoint = {
    "claim-submitted": "api/claim", "part-dispatched": "api/dispatch",
    "part-acknowledged": "api/ack", "settlement": "api/settlement", "credit-note": "api/credit-note"
  };

  byId("event-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    var type = byId("e-type").value;
    var jobRef = byId("e-job").value;
    if (!jobRef) { flash("Log a repair first, then record events against it.", "bad"); return; }
    var body = { jobRef: jobRef, note: byId("e-note").value };
    var sup = byId("e-supersedes").value;
    if (sup !== "") body.supersedes = Number(sup);
    if (type === "claim-submitted") { body.claimId = byId("e-claimid").value; body.submittedOn = byId("e-submitted").value; }
    else if (type === "part-dispatched") { body.ref = byId("e-dispatchref").value; body.onDate = byId("e-dispatchon").value; }
    else if (type === "part-acknowledged") { body.ref = byId("e-ackref").value; body.onDate = byId("e-ackon").value; }
    else if (type === "settlement") {
      body.result = byId("e-result").value;
      body.settledAmount = byId("e-settledamount").value.trim();
      body.settledOn = byId("e-settledon").value; body.oemRef = byId("e-oemref").value;
    } else if (type === "credit-note") {
      body.creditNoteNo = byId("e-cnno").value; body.creditNoteDate = byId("e-cndate").value;
      body.creditAmount = byId("e-cnamount").value.trim();
      body.isGst = byId("e-cngst").checked; body.buyerReversed = byId("e-cnreversed").checked;
    }
    api("POST", eventEndpoint[type], body).then(function () {
      flash("Recorded.", "ok");
      byId("event-form").reset();
      resetEvent();
      showEventGroup();
      return loadWorklist();
    }).catch(fail);
  });
  byId("event-form").addEventListener("reset", function () { window.setTimeout(function () { resetEvent(); showEventGroup(); }, 0); });

  function loadJobSelect() {
    var sel = byId("e-job");
    var previous = sel.value;
    clear(sel);
    var refs = [];
    (worklist ? worklist.rows : []).forEach(function (r) { if (r.status !== "no-job") refs.push(r.jobRef); });
    if (!refs.length) { sel.appendChild(new Option("— log a repair first —", "")); return; }
    refs.forEach(function (ref) { sel.appendChild(new Option(ref, ref)); });
    if (previous) sel.value = previous;
  }

  /* ---------- the ledger ---------- */

  var typeLabel = {
    "job-logged": "Repair logged", "claim-submitted": "Claim raised", "part-dispatched": "Part dispatched",
    "part-acknowledged": "Part acknowledged", "settlement": "Settlement", "credit-note": "Credit note"
  };

  function loadLedger() {
    return api("GET", "api/ledger").then(function (data) {
      var host = byId("ledger-body");
      clear(host);
      var entries = data.entries || [];
      byId("ledger-empty").hidden = entries.length > 0;
      var superseded = {};
      entries.forEach(function (e) { if (e.supersedes !== undefined && e.supersedes !== null) superseded[e.supersedes] = true; });

      entries.forEach(function (e) {
        var row = el("div", "entry" + (superseded[e.index] ? " superseded" : ""));
        var head = el("div", "ehead");
        head.appendChild(el("span", "eidx", "#" + e.index));
        head.appendChild(el("span", "etype", typeLabel[e.type] || e.type));
        head.appendChild(el("span", "ejob", e.jobRef));
        if (e.supersedes !== undefined && e.supersedes !== null) head.appendChild(el("span", "basis convention", "corrects #" + e.supersedes));
        if (superseded[e.index]) head.appendChild(el("span", "basis", "superseded"));
        row.appendChild(head);
        row.appendChild(el("p", "edetail", entryDetail(e)));
        var foot = el("div", "efoot");
        foot.appendChild(el("span", "ehash", "hash " + (e.hash || "").slice(0, 16) + "…"));
        if (!superseded[e.index]) {
          var correct = el("button", null, "Correct");
          correct.type = "button";
          correct.addEventListener("click", function () { startCorrection(e); });
          foot.appendChild(correct);
        }
        row.appendChild(foot);
        host.appendChild(row);
      });
    }).catch(fail);
  }

  function entryDetail(e) {
    switch (e.type) {
      case "job-logged": return (e.oem || "") + " " + (e.model || "") + " · repaired " + (e.repairedOn || "?") +
        " · claimed " + money((e.labour || 0) + (e.parts || 0)) + " " + (e.currency || "") + " · " + e.taxRegime +
        (e.partReturnable ? " · core to return" : "");
      case "claim-submitted": return "claim " + (e.claimId || "") + " submitted " + (e.submittedOn || "?");
      case "part-dispatched": return "dispatched " + (e.ref || "") + " on " + (e.onDate || "?");
      case "part-acknowledged": return "acknowledged " + (e.ref || "") + " on " + (e.onDate || "?");
      case "settlement": return e.result + " · " + money(e.settledAmount || 0) + " on " + (e.settledOn || "?") +
        (e.oemRef ? " · OEM ref " + e.oemRef : "");
      case "credit-note": return "credit note " + (e.creditNoteNo || "") + " · " + money(e.creditAmount || 0) +
        (e.isGst ? " · GST" : "") + (e.buyerReversed ? " · buyer reversed" : "");
    }
    return "";
  }

  // startCorrection opens the right form, pre-filled, with supersedes set.
  function startCorrection(e) {
    if (e.type === "job-logged") {
      byId("r-supersedes").value = e.index;
      byId("r-jobref").value = e.jobRef;
      byId("r-oem").value = e.oem || ""; byId("r-model").value = e.model || "";
      byId("r-serial").value = e.serial || ""; byId("r-defect").value = e.defect || "";
      byId("r-repaired").value = e.repairedOn || ""; byId("r-regime").value = e.taxRegime || "IN-GST";
      byId("r-labour").value = money(e.labour || 0); byId("r-parts").value = money(e.parts || 0);
      byId("r-currency").value = e.currency || "";
      byId("r-returnable").checked = !!e.partReturnable; byId("r-partdesc-field").hidden = !e.partReturnable;
      byId("r-partdesc").value = e.partDesc || ""; byId("r-note").value = e.note || "";
      byId("repair-heading").textContent = "Correct the repair for " + e.jobRef;
      byId("r-submit").textContent = "Save correction";
      show("repair");
      window.scrollTo(0, 0);
      return;
    }
    byId("e-supersedes").value = e.index;
    byId("e-type").value = e.type;
    showEventGroup();
    loadJobSelect();
    byId("e-job").value = e.jobRef;
    if (e.type === "claim-submitted") { byId("e-claimid").value = e.claimId || ""; byId("e-submitted").value = e.submittedOn || ""; }
    else if (e.type === "part-dispatched") { byId("e-dispatchref").value = e.ref || ""; byId("e-dispatchon").value = e.onDate || ""; }
    else if (e.type === "part-acknowledged") { byId("e-ackref").value = e.ref || ""; byId("e-ackon").value = e.onDate || ""; }
    else if (e.type === "settlement") {
      byId("e-result").value = e.result || "settled";
      byId("e-settledamount").value = e.settledAmount ? money(e.settledAmount) : "";
      byId("e-settledon").value = e.settledOn || ""; byId("e-oemref").value = e.oemRef || "";
    } else if (e.type === "credit-note") {
      byId("e-cnno").value = e.creditNoteNo || ""; byId("e-cndate").value = e.creditNoteDate || "";
      byId("e-cnamount").value = money(e.creditAmount || 0);
      byId("e-cngst").checked = !!e.isGst; byId("e-cnreversed").checked = !!e.buyerReversed;
    }
    byId("e-note").value = e.note || "";
    byId("event-heading").textContent = "Correct the " + (typeLabel[e.type] || e.type).toLowerCase() + " for " + e.jobRef;
    byId("e-submit").textContent = "Save correction";
    show("event");
    window.scrollTo(0, 0);
  }

  byId("verify-run").addEventListener("click", function () {
    api("GET", "api/verify").then(function (v) {
      var host = byId("verify-answer");
      clear(host);
      var box = el("div", "verdict " + (v.ok ? "yes" : "no"));
      box.appendChild(el("p", "k", v.entries + " entries"));
      box.appendChild(el("p", "v", v.ok ? "Ledger intact" : "Ledger broken"));
      box.appendChild(el("p", "sub", v.ok
        ? "Every entry hashes exactly as it was recorded; nothing has been altered."
        : v.reason));
      host.appendChild(box);
    }).catch(fail);
  });

  byId("worklist-print").addEventListener("click", function () { window.print(); });

  /* ---------- settings ---------- */

  function drawSettings() {
    byId("b-name").value = state.business.name || "";
    byId("b-locality").value = state.business.locality || "";
    byId("b-gstin").value = state.business.gstin || "";
    byId("p-ageing").value = state.params.ageingDays;
    byId("p-currency").value = state.params.defaultCurrency || "";
    byId("p-regime").value = state.params.defaultTaxRegime || "IN-GST";
    byId("data-file").textContent = state.dataFile;
    byId("data-file").setAttribute("title", state.dataFile);
    byId("data-file-full").textContent = state.dataFile;
    byId("r-currency").setAttribute("placeholder", state.params.defaultCurrency || "INR");
    byId("r-regime").value = state.params.defaultTaxRegime || "IN-GST";
  }

  byId("settings-save").addEventListener("click", function () {
    api("PUT", "api/settings", {
      business: { name: byId("b-name").value, locality: byId("b-locality").value, gstin: byId("b-gstin").value },
      params: {
        ageingDays: Number(byId("p-ageing").value) || state.defaults.ageingDays,
        defaultCurrency: byId("p-currency").value.trim() || "INR",
        defaultTaxRegime: byId("p-regime").value
      }
    }).then(function (fresh) {
      state = fresh;
      drawSettings();
      flash("Settings saved.", "ok");
      return loadWorklist();
    }).catch(fail);
  });

  byId("asof").addEventListener("change", function () { loadWorklist().catch(fail); });

  /* ---------- start ---------- */

  api("GET", "api/state").then(function (fresh) {
    state = fresh;
    byId("asof").value = fresh.today;
    byId("r-repaired").value = fresh.today;
    byId("e-submitted").value = fresh.today;
    byId("e-dispatchon").value = fresh.today;
    byId("e-ackon").value = fresh.today;
    byId("e-settledon").value = fresh.today;
    byId("e-cndate").value = fresh.today;
    drawSettings();
    return loadWorklist().then(function () { loadJobSelect(); showEventGroup(); });
  }).catch(function (err) {
    flash("The tool could not be reached: " + (err.message || err), "bad");
  });
})();
