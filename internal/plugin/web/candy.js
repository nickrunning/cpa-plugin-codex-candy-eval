"use strict";

const candyExpanded = new Set();
const candyAnswersExpanded = new Set();
const candySelected = new Set();

const candyRuns = () => boundedInput("candy-runs", 1, 10);

const candyScopeMatch = (r) => r.model === $("candy-model").value && (r.effort || "none") === $("candy-effort").value;
const CANDY_STATUS = { correct: ["ok", "答对"], wrong: ["bad", "答错"], failed: ["err", "出错"], skipped: ["skip", "已跳过"] };
const candyKind = (r) => (CANDY_STATUS[r.status] || CANDY_STATUS.failed)[0];
const candyVerdict = (r) => statusPill(candyKind(r), (CANDY_STATUS[r.status] || CANDY_STATUS.failed)[1]);
const candyRecordMeta = (r) => `<div class="result-meta">${candyVerdict(r)}${metric("calendar", "测试时间", fmtTime(r.time))}${modelMeta(r)}</div>`;
// Answers come from untrusted upstreams: raw HTML is escaped, links and images stay text, and Temml
// refuses commands that need trust, such as \href. The CJK plugin lets emphasis close after full-width
// punctuation, as in **答案：**21.
const markdown = markdownit({ breaks: true }).disable(["link", "image", "autolink"])
  .use(markdownItCjkFriendly).use(texmath, { engine: temml, delimiters: ["dollars", "brackets"] });
const answerHTML = (r) => r.error ? esc(r.error) : markdown.render(r.answer || "");
const answerKey = (credentialID, r) => JSON.stringify([credentialID, r.id]);
const answerToggle = (open) => `${icon("chevron-right", "chev")}${open ? "收起" : "展开"}`;

function candyHistory(a, r) {
  const key = answerKey(a.id, r);
  const answerOpen = candyAnswersExpanded.has(key);
  const bodyID = `answer-${encodeURIComponent(a.id)}-${encodeURIComponent(r.id)}`;
  return historyCard(r, `<div class="answer ${answerOpen ? "expanded" : ""}">${candyVerdict(r)}
    <button class="answer-toggle" type="button" data-answer="${esc(key)}" aria-expanded="${answerOpen}" aria-controls="${esc(bodyID)}" aria-label="${answerOpen ? "收起文本" : "展开文本"}">${answerToggle(answerOpen)}</button>
    <div id="${esc(bodyID)}" class="answer-content ${r.error ? "error" : "markdown"}">${answerHTML(r)}</div>
  </div>`);
}

function renderCandyRow(a) {
  const records = a.candies, last = records.at(-1);
  const graded = records.filter((r) => candyScopeMatch(r) && (r.status === "correct" || r.status === "wrong"));
  const correct = graded.filter((r) => r.status === "correct").length;

  const rate = graded.length
    ? `<b class="mono">${Math.round((correct / graded.length) * 100)}%</b><small class="mono">${correct}/${graded.length}</small>`
    : `<span class="none">—</span>`;
  const marks = records.map((r) => `<button class="mark-hit" type="button" data-credential="${esc(a.id)}" data-record="${esc(r.id)}" aria-label="${esc(`${fmtTime(r.time)} ${modelName(r)} ${CANDY_STATUS[r.status]?.[1] || ""}`)}">${icon(STATUS_ICONS[candyKind(r)], `mark ${candyKind(r)} ${candyScopeMatch(r) ? "" : "dim"}`)}</button>`).join("");
  const progress = a.running?.test === "candy" && `${a.running.done}/${a.running.total}`;
  const blocker = runBlocker("candy", a);
  const button = progress
    ? `<button class="btn ghost" type="button" aria-label="测试中 ${progress}" data-tip disabled>${icon("loader-circle", "spin")}<span class="mono">${progress}</span></button>`
    : `<button class="btn" type="button" data-candy-run="${esc(a.id)}" ${disabledFor(blocker)}>${icon("play")}测试</button>`;

  return credentialRow({
    test: "candy", credential: a, selected: candySelected.has(a.id), open: candyExpanded.has(a.id), selectable: !blocker, button,
    result: latestResult(last, candyVerdict), meta: `<div class="rate">${rate}</div><div class="marks">${marks}</div>`, tested: records.length > 0,
    history: () => [...records].reverse().map((r) => candyHistory(a, r)).join(""),
  });
}

function runCandy(body) {
  if (!$("candy-toolbar").reportValidity()) return;
  return startTest("candy", { ...body, model: $("candy-model").value, effort: $("candy-effort").value, runs: candyRuns() });
}

function candyTip(target) {
  const r = credentials.find((a) => a.id === target.dataset.credential)?.candies.find((r) => r.id === target.dataset.record);
  return r ? `${candyRecordMeta(r)}
    <div class="metrics">${r.status === "skipped" ? "" : metrics(r)}</div>
    <div class="tip-text ${r.error ? "error" : "markdown"}">${answerHTML(r)}</div>` : "";
}

let passiveSettings = null;
const passiveExpanded = new Set();

function passiveVerdict(s) {
  const pill = s.missing
    ? statusPill(s.missing > 1 ? "bad" : "err", s.missing > 1 ? `连续缺失 ${s.missing} 次` : "首次缺失")
    : statusPill("ok", s.last_missing ? "响应头已恢复" : "响应头完整");
  return pill + (s.overloaded ? ' <span class="overload">过载 502</span>' : "");
}

function recheckButton(a, model) {
  const blocker = runBlocker("candy", a) || (!catalogCache.models?.ids.includes(model) && "模型列表中没有此模型");
  return `<button type="button" class="btn ghost" data-recheck="${esc(a.id)}" data-model="${esc(model)}" aria-label="复测 ${esc(model)} 一次" ${disabledFor(blocker)}>${a.running?.test === "candy" ? "测试中" : "复测一次"}</button>`;
}

function passiveModelRow(a, [model, s]) {
  const candy = a.candies.findLast((r) => r.model === model);
  const last = candy ? `最近糖果题 ${candyVerdict(candy)}<small>${fmtTime(candy.time)}</small>` : "暂无答题结果";
  return `<div class="passive-model">
    <div><b class="mono">${esc(model)}</b><small>检测 ${fmtNum(s.total)} 次 · 缺失 ${fmtNum(s.failures)} 次</small></div>
    <div>${passiveVerdict(s)}<small>${fmtTime(s.checked_at)}${!s.missing && s.last_missing ? " · 上次缺失 " + fmtTime(s.last_missing) : ""}</small></div>
    <div>${last}</div>${recheckButton(a, model)}
  </div>`;
}

function passiveRow({ a, entries, total, failures }) {
  const [model, s] = entries[0];
  const open = passiveExpanded.has(a.id);
  const recent = entries.flatMap(([model, sample]) => (sample.recent || []).map((r) => ({ ...r, model })))
    .sort((x, y) => Date.parse(x.at) - Date.parse(y.at)).slice(-20);
  const marks = recent.map((r) => {
    const kind = r.missing ? "bad" : "ok";
    const label = `${fmtTime(r.at)} · ${r.model} · ${r.missing ? "响应头缺失" : "响应头完整"}`;
    return `<button class="mark-hit" type="button" aria-label="${esc(label)}" data-tip>${icon(STATUS_ICONS[kind], "mark " + kind)}</button>`;
  }).join("");
  return `<div class="row ${open ? "open" : ""}">
    <div class="passive-row row-main" data-passive-id="${esc(a.id)}">
      ${credentialView(a, open)}
      <div class="passive-status">${passiveVerdict(s)}<small>${esc(model)} · ${fmtTime(s.checked_at)}</small></div>
      <div class="passive-total"><b class="mono">${fmtNum(total)}</b> 次<small>缺失 ${fmtNum(failures)} 次</small></div>
      <div class="marks">${marks || '<span class="none">—</span>'}</div>
      ${recheckButton(a, model)}
    </div>
    ${open ? entries.map(entry => passiveModelRow(a, entry)).join("") : ""}
  </div>`;
}

function renderIncidents() {
  const history = $("passive-history"), list = $("passive-incidents");
  const events = [];
  let count = 0;
  for (const a of credentials) {
    for (const [model, s] of Object.entries(a.passive || {})) {
      count += s.incidents?.length || 0;
      if (history.open) {
        for (const e of s.incidents || []) events.push({ a, model, e, active: s.missing && e.last === s.checked_at });
      }
    }
  }
  history.hidden = !count && !passiveSettings?.enabled;
  $("passive-history-count").textContent = `异常历史 · 近 90 天 ${fmtNum(count)} 起`;
  if (!history.open || !count) {
    list.innerHTML = history.open && !history.hidden ? '<p>近 90 天暂无异常记录。</p>' : "";
    return;
  }
  events.sort((x, y) => Date.parse(y.e.start) - Date.parse(x.e.start));
  list.innerHTML = events.map(({ a, model, e, active }) => `<div class="passive-event">
    <div class="credential"><b class="name">${esc(a.email || a.name || a.id)}</b><small class="mono">${esc(model)}</small></div>
    <div>首次 ${fmtTime(e.start)}${e.start !== e.last ? `<small>末次 ${fmtTime(e.last)}</small>` : ""}</div>
    <div>缺失 ${fmtNum(e.count)} 次${e.overloaded ? ' <span class="overload">过载 502</span>' : ""}</div>
    <div>${e.recovered ? "已恢复 " + fmtTime(e.recovered) : active ? "尚未恢复" : "无恢复记录"}</div>
  </div>`).join("");
}

function changePassive(change) {
  if (pending || !passiveSettings) return;
  const { enabled, auto_discover, models, excluded = [] } = { ...passiveSettings, ...change };
  if (enabled && !auto_discover && !models.length) {
    setNotice("flash", "手动模式需要至少勾选一个模型。", "warning");
    renderPassive();
    return;
  }
  return update("保存被动检测设置失败", async () => {
    passiveSettings = await api(BASE + "/passive/settings", { method: "PUT", body: { enabled, auto_discover, models, excluded } });
    $("passive-id").value = "";
  });
}

function selectPassiveModel(id, checked) {
  const models = new Set(passiveSettings.models);
  const excluded = new Set(passiveSettings.excluded);
  if (checked) {
    models.add(id);
    excluded.delete(id);
  } else {
    models.delete(id);
    excluded.add(id);
  }
  return changePassive({ models: [...models], excluded: [...excluded] });
}

function renderPassive() {
  const { enabled, auto_discover, models = [], discovered = [], excluded = [] } = passiveSettings || {};
  const selected = new Set(models);
  if (auto_discover) {
    for (const id of discovered) if (!excluded.includes(id)) selected.add(id);
  }
  const disabled = pending || !passiveSettings;
  $("passive-enabled").disabled = disabled;
  $("passive-enabled").checked = !!enabled;
  $("passive-auto").disabled = disabled;
  $("passive-auto").checked = !!auto_discover;
  $("passive-help").textContent = auto_discover
    ? "自动加入返回完整 Safety Buffering 响应头的 Codex 模型。取消勾选后不再自动加入。"
    : "仅监测手动勾选的 Codex 模型。";
  $("passive-selection").textContent = `监测模型 · 已选 ${selected.size} 个`;
  $("passive-id").disabled = disabled;
  $("passive-add").querySelector("button").disabled = disabled;
  const catalog = (catalogCache.models?.ids || []).filter((id) => /^gpt-/i.test(id) && !/[()]/.test(id));
  const choices = [...new Set([...models, ...discovered, ...excluded, ...catalog])].sort(compareModels);
  $("passive-models").innerHTML = choices.map((model) => {
    const automatic = selected.has(model) && !models.includes(model);
    return `<label><input type="checkbox" value="${esc(model)}" ${selected.has(model) ? "checked" : ""} ${disabled ? "disabled" : ""}>${esc(model)}${automatic ? '<small class="tag">自动发现</small>' : ""}</label>`;
  }).join("");
  renderIncidents();
  if (!enabled) {
    $("passive-count").textContent = passiveSettings ? "已关闭" : "等待读取设置";
    $("passive-rows").innerHTML = "";
    return;
  }
  // One row per credential. A newer success on another model cannot hide an alert.
  const rows = [];
  let checks = 0, alerts = 0;
  for (const a of credentials) {
    const entries = Object.entries(a.passive || {}).filter(([model, s]) => selected.has(model) && s.checked_at);
    if (!entries.length) continue;
    entries.sort(([, x], [, y]) => y.missing - x.missing || Date.parse(y.checked_at) - Date.parse(x.checked_at));
    const total = entries.reduce((sum, [, s]) => sum + (s.total || 0), 0);
    const failures = entries.reduce((sum, [, s]) => sum + (s.failures || 0), 0);
    const focus = entries[0][1];
    if (focus.missing) alerts++;
    checks += total;
    rows.push({ a, entries, total, failures, focus });
  }
  rows.sort((x, y) => y.focus.missing - x.focus.missing || Date.parse(y.focus.checked_at) - Date.parse(x.focus.checked_at));
  $("passive-count").innerHTML = rows.length
    ? `正常 ${rows.length - alerts} · ${alerts ? statusPill(rows[0].focus.missing > 1 ? "bad" : "err", "异常 " + alerts) : "异常 0"} · 累计检测 ${fmtNum(checks)} 次`
    : "已开启 · 等待有效请求";
  $("passive-rows").innerHTML = rows.length ? `<div class="passive-row passive-head"><span>凭证</span><span>当前状态</span><span>累计检测</span><span>最近 20 次</span><span></span></div>${rows.map(passiveRow).join("")}` : "";
}

function renderCandy() {
  renderPassive();
  $("candy-rate-scope").textContent = `正确率按 ${modelName({ model: $("candy-model").value, effort: $("candy-effort").value })} 统计`;
  renderSelection("candy", candySelected, "测试");
  $("candy-clear").disabled = pending || credentials.every((a) => !a.candies.length);
  renderList("candy", renderCandyRow);
}

function initializeCandy() {
  $("passive-enabled").addEventListener("change", (e) => changePassive({ enabled: e.target.checked }));
  $("passive-auto").addEventListener("change", (e) => changePassive({ auto_discover: e.target.checked }));
  $("passive-models").addEventListener("change", (e) => selectPassiveModel(e.target.value, e.target.checked));
  $("passive-add").addEventListener("submit", (e) => {
    e.preventDefault();
    const id = $("passive-id").value.trim();
    if (id && passiveSettings) selectPassiveModel(id, true);
  });
  $("passive-history").addEventListener("toggle", renderIncidents);
  $("passive-rows").addEventListener("click", (e) => {
    const mark = e.target.closest(".mark-hit");
    if (mark) return showTip(mark);
    const row = e.target.closest("[data-passive-id]");
    if (row && !e.target.closest("[data-recheck]")) {
      const id = row.dataset.passiveId;
      passiveExpanded.has(id) ? passiveExpanded.delete(id) : passiveExpanded.add(id);
      renderPassive();
      return;
    }
    const button = e.target.closest("[data-recheck]");
    if (!button || button.disabled) return;
    const { recheck, model } = button.dataset;
    return startTest("candy", { credential_ids: [recheck], model, effort: $("candy-effort").value, runs: 1 });
  });
  fillSelect("candy-effort", DEFAULT_EFFORTS, preference("candy-effort", DEFAULT_EFFORT), DEFAULT_EFFORT);
  $("candy-runs").value = preference("candy-runs", 1);
  $("candy-runs").value = candyRuns();

  for (const id of ["candy-model", "candy-effort"]) $(id).addEventListener("change", render);
  $("candy-runs").addEventListener("change", () => { $("candy-runs").value = candyRuns(); });
  $("candy-rows").addEventListener("click", (e) => {
    if (e.target.closest("label")) return;
    const hit = e.target.closest("[data-record]");
    if (hit) return showTip(hit);
    const toggle = e.target.closest("[data-answer]");
    if (toggle) {
      const key = toggle.dataset.answer;
      const open = !candyAnswersExpanded.has(key);
      open ? candyAnswersExpanded.add(key) : candyAnswersExpanded.delete(key);
      toggle.closest(".answer").classList.toggle("expanded", open);
      toggle.setAttribute("aria-expanded", open);
      toggle.setAttribute("aria-label", open ? "收起文本" : "展开文本");
      toggle.innerHTML = answerToggle(open);
      return;
    }
    const btn = e.target.closest("[data-candy-run]");
    if (btn) return runCandy({ credential_ids: [btn.dataset.candyRun] });
    const row = e.target.closest("[data-row]");
    if (!row) return;
    const id = row.dataset.row;
    candyExpanded.has(id) ? candyExpanded.delete(id) : candyExpanded.add(id);
    render();
  });
}
