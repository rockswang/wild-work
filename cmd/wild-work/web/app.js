// wild-work 管理面板前端（原生 JS，无构建步骤，直接 fetch 管理 API）
"use strict";

const $ = (id) => document.getElementById(id);

// ---------- API 封装 ----------
// 管理 API 会话：cookie 为 HttpOnly 不读（fetch 需 same-origin 自动携带），
// 前端只持有「口令指纹」用于判断登录态（session=state.auth_session）。
let authSession = "";
async function api(path, body) {
  const opts = { method: "GET", headers: { "Content-Type": "application/json" }, credentials: "same-origin" };
  if (body !== undefined) {
    opts.method = "POST";
    opts.body = JSON.stringify(body);
  }
  const resp = await fetch(path, opts);
  const data = await resp.json().catch(() => ({}));
  if (!resp.ok) {
    if (resp.status === 401 && data.need_login) showLogin(); // 会话失效：即时弹登录层
    throw new Error(data.error || ("请求失败 " + resp.status));
  }
  return data;
}

// ---------- 管理面板登录 ----------
// 注意：id 一律带 admin 前缀，与「添加账号」弹层（loginOverlay/loginMsg）语义不同，切勿混用。
// 已渲染过面板数据时不再只盖一层遮罩，而是整页重载：彻底清掉 DOM/内存里的账号与密钥
// （登出或会话失效后残留展示不安全）。首次加载（state 为 null）不重载，避免死循环。
function showLogin(msg) {
  const hadData = state !== null;
  state = null;
  if (hadData) { location.reload(); return; }
  $("adminLoginOverlay").classList.remove("hidden");
  $("adminLoginErr").textContent = msg || "";
  $("adminLoginPass").focus();
}

async function submitLogin() {
  const pass = $("adminLoginPass").value;
  if (!pass) { $("adminLoginErr").textContent = "请输入管理员密码"; return; }
  $("btnAdminLogin").disabled = true;
  try {
    const r = await api("/api/auth/login", { password: pass });
    authSession = r.session || "";
    $("adminLoginPass").value = "";
    $("adminLoginOverlay").classList.add("hidden");
    await loadState();
    await loadFees();
  } catch (e) {
    $("adminLoginErr").textContent = e.message;
  } finally {
    $("btnAdminLogin").disabled = false;
  }
}

async function logout(msg) {
  try { await api("/api/auth/logout", {}); } catch (e) { /* 会话已失效也继续收敛到登录层 */ }
  authSession = "";
  showLogin(msg || "已退出登录");
}

// ensureSession 重新探测登录态：未登录弹登录层，否则加载面板数据。
// 用于密码变更/清空后重新同步（改密码会作废旧会话，清空密码则鉴权消失）。
async function ensureSession(msg) {
  try {
    const st = await api("/api/auth/state");
    if (st.auth_enabled && !st.auth_session) { showLogin(msg); return; }
    authSession = st.auth_session || "";
  } catch (e) { showLogin(msg); return; }
  await loadState();
}

// ---------- 工具 ----------
function esc(s) {
  return String(s == null ? "" : s).replace(/[&<>"']/g, (c) => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
  }[c]));
}

let toastTimer = null;
function toast(msg) {
  const t = $("toast");
  t.textContent = msg;
  t.classList.remove("hidden");
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => t.classList.add("hidden"), 3000);
}

function shortUid(uid) {
  if (!uid) return "";
  return uid.length <= 12 ? uid : uid.slice(0, 6) + "…" + uid.slice(-4);
}

// fmtDateTime24 时间戳 → "MM-DD HH:MM"（强制 24 小时制，两位补零）。
// 不用 toLocaleString：它随浏览器 locale/ICU 走，某些环境会渲染成
// 12 小时制（7:07 PM）或「上午/下午」前缀，与全站 24h 制口径不一致。
function fmtDateTime24(ts) {
  const d = new Date(ts * 1000);
  const p = (n) => String(n).padStart(2, "0");
  return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

// fmtLeft 解冻时刻（unix 秒）→ 「剩 X 时 X 分」；已过期返回「即将解冻」。
// 冷却跨零点时 24h 制绝对时刻（如 10-18 07:07 = 次日清晨）极易被误读成
// 「19 点被 12 小时制截成 7 点」，并列相对时长后不再歧义。
function fmtLeft(untilTs) {
  const sec = untilTs - Date.now() / 1000;
  if (sec <= 0) return "即将解冻";
  const m = Math.floor(sec / 60);
  if (m < 60) return `剩 ${m} 分`;
  return `剩 ${Math.floor(m / 60)} 时 ${String(m % 60).padStart(2, "0")} 分`;
}

// shortKey 顶栏 API-Key 中间省略（同 shortUid 风格），完整值存 data-key 供复制。
function shortKey(k) {
  return k.length <= 24 ? k : k.slice(0, 6) + "…" + k.slice(-4);
}

// ---------- 全局状态 ----------
let state = null;

// ---------- 数据加载 ----------
async function loadState() {
  state = await api("/api/state");
  // 账号数据已变（刷新/签到/增删），明细缓存随之失效，避免 tooltip 展示旧余额。
  detailCache = {};
  render();
}

async function loadFees() {
  try {
    const fees = await api("/api/fees");
    lastFees = fees; // 供模型查找面板取全渠道模型（纯前端，不改后端）
    renderFees(fees);
  } catch (e) { /* 费率接口失败不阻塞 */ }
}

async function refreshFees() {
  $("btnRefreshFees").disabled = true;
  try {
    await api("/api/fees/refresh", {});
    const fees = await api("/api/fees");
    lastFees = fees;
    renderFees(fees);
    toast("模型列表和费率已刷新");
  } catch (e) { toast(e.message); } finally {
    $("btnRefreshFees").disabled = false;
  }
}

// ---------- 模型查找（纯前端：从最近一次 /api/fees 结果里按关键字过滤） ----------
// lastFees 最近一次费率接口响应（loadFees/refreshFees 填充）；查找面板读它取全渠道模型。
let lastFees = null;

// collectAllModels 展平全渠道模型，附带裸名/完整 ID（完整 ID = 渠道/模型，即客户端该填的名字）。
function collectAllModels() {
  const out = [];
  for (const ch of (lastFees && lastFees.channels) || []) {
    for (const m of ch.models || []) {
      const raw = m.model;
      const short = raw.includes("/") ? raw.slice(raw.indexOf("/") + 1) : raw;
      // 完整 ID 一律取服务端给的 m.id（与 /v1/models、provider.PublicModelID 同源）；
      // 缺字段时退回旧拼接规则（兼容旧后端缓存）：上游 ID 自带命名空间（cline-free/*）
      // 的渠道由服务端直接透传上游 ID，不再补 `<渠道>/` 前缀（R59）。
      const full = m.id || (ch.channel && !raw.startsWith(`${ch.channel}/`) ? `${ch.channel}/${raw}` : raw);
      out.push({ ch: ch.channel, m, short, full });
    }
  }
  return out;
}

function openModelSearch() {
  $("modelSearchOverlay").classList.remove("hidden");
  const inp = $("modelSearchInput");
  inp.value = "";
  renderModelSearch("");
  inp.focus();
}
function closeModelSearch() { $("modelSearchOverlay").classList.add("hidden"); }

// renderModelSearch 按关键字过滤全渠道模型并渲染（对话框固定高度，结果在 .ms-list 内滚动）。
// 关键字匹配完整 ID 或裸名（大小写不敏感）——两处都包含渠道名，故搜渠道亦可。
function renderModelSearch(q) {
  const kw = String(q || "").trim().toLowerCase();
  const all = collectAllModels();
  const hit = kw ? all.filter((x) => x.full.toLowerCase().includes(kw) || x.short.toLowerCase().includes(kw)) : all;
  const box = $("modelSearchList");
  if (!hit.length) {
    box.innerHTML = `<div class="ms-empty">${all.length ? "无匹配模型" : "费率数据尚未加载，请点「刷新」后再试"}</div>`;
  } else {
    box.innerHTML = hit.map(({ ch, m, short, full }) => {
      const caps = [m.supports_images ? "👁" : "", m.supports_image_generation ? "🎨" : "", m.supports_reasoning ? "🧠" : ""].join("");
      // 档位小字（issue #96）：上游声明才显示
      const eff = (m.reasoning_efforts && m.reasoning_efforts.length)
        ? `<span class="ms-eff" title="思考档位：${esc(m.reasoning_efforts.join("·"))}${m.default_reasoning_effort ? `（默认 ${m.default_reasoning_effort}）` : ""}">${esc(m.reasoning_efforts.join("·"))}</span>` : "";
      const ctx = (m.has_context && m.context_window)
        ? `<span title="上下文窗口：${esc(fmtTokensCompact(m.context_window))} tokens（${m.hand_measured ? "本工具实测，仅供参考" : "上游接口返回"}）">(${esc(fmtTokensCompact(m.context_window))}${m.hand_measured ? "*" : ""})</span>` : "";
      const rate = m.free ? "Free" : (m.priced ? `x${m.rate.toFixed(2)}` : "unknown");
      return `<div class="ms-row" data-mid="${esc(full)}" role="button" tabindex="0" title="点击复制完整模型 ID：${esc(full)}">`
        + chBadge(ch)
        + `<span class="ms-name">${esc(short)}</span>`
        + `<span class="ms-tags">${ctx}${caps}${eff}</span>`
        + `<span class="ms-rate">${esc(rate)}</span>`
        + `</div>`;
    }).join("");
  }
  // 底部提示：命中数（结果全量渲染，列表本身可滚动，故不再提示「未显示」）。
  $("modelSearchFoot").textContent = !all.length ? ""
    : (hit.length === 0 ? "无匹配" : `共 ${hit.length} 个匹配`);
}

// ---------- 配置区模糊搜索下拉（combobox）：模型ID / 思考档位输入框复用「查找模型」数据 ----------
// attachModelPicker 把 <input> 升级为可搜索下拉：focus/input 渲染候选（数据源与「查找模型」
// 弹层同源——lastFees 缓存展平，字段与文案对齐 renderModelSearch），↑↓ 高亮、Enter 选中、
// Esc / 失焦 / 点击外部关闭；仍可自由手输（无匹配不强制选择，输入框即 combobox）。
// opts.onPick(id)：选中回调（缺省=仅回填并关菜单）；
// opts.enterAction(e)：菜单关闭时按回车的原行为（如「跳到下一个输入框 / 提交」）；
// opts.stayOpen：多选模式——点选后不关菜单、清空输入、刷新候选（配合 excludeSet 连续多选）；
// opts.multiAccum：累积多选——逗号分隔逐个追加，过滤关键字取末段、已累积段从候选隐藏；
// opts.excludeSet()：返回需在候选中完全隐藏的模型集合（完整 ID 精确等值 -> true）。
let pkOpenMenu = null;
function pkClose() {
  document.querySelectorAll(".pk-menu.open").forEach((m) => m.classList.remove("open"));
  pkOpenMenu = null;
}
// 点击任意输入框/菜单之外的区域关闭当前下拉（capture 保证先于其他 mousedown 处理器）
document.addEventListener("mousedown", (e) => {
  if (!pkOpenMenu) return;
  if (e.target.closest(".pk-wrap")) return;
  pkClose();
}, true);
// pkHl 命中段高亮（先分段转义再拼 <mark>，与 .ms-list 的 mark 样式共用）
function pkHl(text, kw) {
  const k = String(kw || "").trim().toLowerCase();
  if (!k) return esc(text);
  const i = String(text).toLowerCase().indexOf(k);
  if (i < 0) return esc(text);
  return esc(text.slice(0, i)) + "<mark>" + esc(text.slice(i, i + k.length)) + "</mark>" + esc(text.slice(i + k.length));
}
// pkItemHTML 候选项两行富信息：行1 渠道徽标 + 完整 ID（命中段高亮）+ 价格；
// 行2 上下文窗口（实测带 *）/ 能力图标 / 思考档位（含默认）——与 renderModelSearch 逐字对齐。
function pkItemHTML(x, kw) {
  const m = x.m;
  const caps = (m.supports_images ? "👁" : "") + (m.supports_image_generation ? "🎨" : "") + (m.supports_reasoning ? "🧠" : "");
  const ctx = (m.has_context && m.context_window) ? `(${esc(fmtTokens(m.context_window))}${m.hand_measured ? "*" : ""})` : "";
  const eff = (m.reasoning_efforts && m.reasoning_efforts.length)
    ? esc(m.reasoning_efforts.join("·")) + (m.default_reasoning_effort ? `（默认 ${esc(m.default_reasoning_effort)}）` : "") : "";
  const rate = m.free ? "Free" : (m.priced ? `x${(+m.rate).toFixed(2)}` : "unknown");
  return `<div class="pk-item pk-rich" data-id="${esc(x.full)}" title="点击选用 ${esc(x.full)}">`
    + `<div class="pk-line1">${chBadge(x.ch)}<span class="id">${pkHl(x.full, kw)}</span><span class="rate">${esc(rate)}</span></div>`
    + `<div class="pk-line2">${ctx}${caps}${eff ? `<span class="pk-eff">${eff}</span>` : ""}</div></div>`;
}
function attachModelPicker(input, opts) {
  opts = opts || {};
  const wrap = input.closest(".pk-wrap");
  if (!wrap) return;
  let menu = wrap.querySelector(".pk-menu");
  if (!menu) { menu = document.createElement("div"); menu.className = "pk-menu"; wrap.appendChild(menu); }
  let hlIdx = -1;
  function render() {
    let kw, exclude;
    const baseExcl = opts.excludeSet ? opts.excludeSet() : null;
    if (opts.multiAccum) {
      // 累积多选：过滤关键字取末段（最后一个逗号后），已累积段从候选隐藏（精确等值）；
      // 同时合并 excludeSet（如主力模型ID全局排除），每次 render 实时取——主力列表变更即同步可选范围。
      const parts = String(input.value || "").split(/[,，]/);
      kw = (parts[parts.length - 1] || "").trim();
      exclude = baseExcl ? { ...baseExcl } : {};
      for (let k = 0; k < parts.length - 1; k++) { const seg = parts[k].trim(); if (seg) exclude[seg] = true; }
    } else {
      kw = input.value.trim();
      exclude = baseExcl;
    }
    const kwl = kw.toLowerCase();
    const all = collectAllModels();
    const items = all.filter((x) => {
      if (exclude && exclude[x.full]) return false;
      if (!kwl) return true;
      return x.full.toLowerCase().includes(kwl) || x.short.toLowerCase().includes(kwl);
    });
    hlIdx = -1;
    menu.innerHTML = items.length
      ? items.slice(0, 40).map((x) => pkItemHTML(x, kw)).join("")
      : `<div class="pk-empty">${all.length ? "无匹配模型（可继续手动输入）" : "费率数据尚未加载，请点「刷新」后再试"}</div>`;
    menu.classList.add("open");
    pkOpenMenu = menu;
  }
  function pick(id) {
    if (opts.stayOpen && !opts.multiAccum) {
      // 多选（点选即追加）：回调追加后清空输入继续搜；onPick 可能重建 DOM（重渲染），先判连接
      if (opts.onPick) opts.onPick(id);
      if (!input.isConnected) return;
      input.value = "";
      render();
      return;
    }
    if (opts.multiAccum) {
      // 累积多选：选中项替换末段并补逗号，光标留在新末段继续搜索/输入
      const parts = String(input.value || "").split(/[,，]/);
      parts[parts.length - 1] = id;
      input.value = parts.join(",") + ",";
      input.dispatchEvent(new Event("input", { bubbles: true }));
      render();
      return;
    }
    input.value = id;
    input.dispatchEvent(new Event("input", { bubbles: true }));
    pkClose();
    if (opts.onPick) opts.onPick(id); else input.focus();
  }
  function moveHl(d) {
    const nodes = menu.querySelectorAll(".pk-item");
    if (!nodes.length) return;
    hlIdx = (hlIdx + d + nodes.length) % nodes.length;
    nodes.forEach((n, k) => n.classList.toggle("pk-hl", k === hlIdx));
    nodes[hlIdx].scrollIntoView({ block: "nearest" });
  }
  input.addEventListener("focus", render);
  input.addEventListener("click", render);
  input.addEventListener("input", render);
  input.addEventListener("keydown", (e) => {
    if (!menu.classList.contains("open")) { if (e.key === "Enter" && opts.enterAction) opts.enterAction(e); return; }
    // 菜单开着时按键由下拉消化，stopPropagation 防触发 #fbList 上的 Enter 委托（如「回车追加备胎」）
    if (e.key === "ArrowDown") { e.preventDefault(); e.stopPropagation(); moveHl(1); }
    else if (e.key === "ArrowUp") { e.preventDefault(); e.stopPropagation(); moveHl(-1); }
    else if (e.key === "Escape") { pkClose(); }
    else if (e.key === "Enter") {
      e.preventDefault(); e.stopPropagation();
      const nodes = menu.querySelectorAll(".pk-item");
      if (hlIdx >= 0 && nodes[hlIdx]) pick(nodes[hlIdx].dataset.id);
      else if (nodes.length === 1) pick(nodes[0].dataset.id);
      else { pkClose(); if (opts.enterAction) opts.enterAction(e); }
    }
  });
  // 失焦即关（菜单项 mousedown 已 preventDefault，点菜单项不会先触发 blur）
  input.addEventListener("blur", () => setTimeout(pkClose, 120));
  menu.addEventListener("mousedown", (e) => e.preventDefault());
  menu.addEventListener("click", (e) => {
    const it = e.target.closest(".pk-item");
    if (it) pick(it.dataset.id);
  });
}

// 思考档位下拉（单选模糊搜索，交互与模型下拉一致；候选为常见档位，仍可自由输入）。
// 渠道支持什么档位由渠道模型自己决定（后端哑管道不校验），故候选只是输入建议。
const PK_EFFORTS = ["none", "low", "medium", "high", "xhigh", "max"];
function attachEffortPicker(input, opts) {
  opts = opts || {};
  const wrap = input.closest(".pk-wrap");
  if (!wrap) return;
  let menu = wrap.querySelector(".pk-menu");
  if (!menu) { menu = document.createElement("div"); menu.className = "pk-menu"; wrap.appendChild(menu); }
  let hlIdx = -1;
  function render() {
    const kw = input.value.trim().toLowerCase();
    const list = PK_EFFORTS.filter((t) => !kw || t.includes(kw));
    hlIdx = -1;
    menu.innerHTML = list.length
      ? list.map((t) => `<div class="pk-item" data-id="${t}" title="点击选用 ${t}"><span class="id">${pkHl(t, kw)}</span><span class="pk-ch-tag">档位</span></div>`).join("")
      : `<div class="pk-empty">无匹配档位（可自由输入）</div>`;
    menu.classList.add("open");
    pkOpenMenu = menu;
  }
  function pick(id) {
    input.value = id;
    input.dispatchEvent(new Event("input", { bubbles: true }));
    pkClose();
    if (opts.onPick) opts.onPick(id); else input.focus();
  }
  function moveHl(d) {
    const nodes = menu.querySelectorAll(".pk-item");
    if (!nodes.length) return;
    hlIdx = (hlIdx + d + nodes.length) % nodes.length;
    nodes.forEach((n, k) => n.classList.toggle("pk-hl", k === hlIdx));
  }
  input.addEventListener("focus", render);
  input.addEventListener("click", render);
  input.addEventListener("input", render);
  input.addEventListener("keydown", (e) => {
    if (!menu.classList.contains("open")) { if (e.key === "Enter" && opts.enterAction) opts.enterAction(e); return; }
    if (e.key === "ArrowDown") { e.preventDefault(); e.stopPropagation(); moveHl(1); }
    else if (e.key === "ArrowUp") { e.preventDefault(); e.stopPropagation(); moveHl(-1); }
    else if (e.key === "Escape") { pkClose(); }
    else if (e.key === "Enter") {
      e.preventDefault(); e.stopPropagation();
      const nodes = menu.querySelectorAll(".pk-item");
      if (hlIdx >= 0 && nodes[hlIdx]) pick(nodes[hlIdx].dataset.id);
      else if (nodes.length === 1) pick(nodes[0].dataset.id);
      else { pkClose(); if (opts.enterAction) opts.enterAction(e); }
    }
  });
  input.addEventListener("blur", () => setTimeout(pkClose, 120));
  menu.addEventListener("mousedown", (e) => e.preventDefault());
  menu.addEventListener("click", (e) => {
    const it = e.target.closest(".pk-item");
    if (it) pick(it.dataset.id);
  });
}

// ---------- 积分明细浮窗 ----------
// 明细条数可能很多（TraeWork 每个签到奖励都是独立条目，常见 30+），
// 故分页展示：每页 DETAIL_PAGE_SIZE 条，页码状态存在 detailState 里，
// 翻页不重新请求（detailCache 已缓存该账号的完整响应）。
//
// 交互：**点击**积分标签打开，✕ / 点击浮窗之外 / Esc 关闭（三个关闭路径都归一到
// closeCreditDetail）。为什么不用 hover：
//   ① 浮窗开着时后台 loadState() 会重建卡片 DOM，被替换的元素不再派发 mouseleave
//      ⇒ 浮窗变成孤儿、关不掉（用户实际遇到的「经常不能自动关闭」就是这个）；
//   ② 触屏设备不派发 mouseenter/mouseleave，手机上既打不开也关不掉；
//   ③ hover 模型把「翻页」与「移出即关」耦合成矛盾诉求（要翻页就得移进浮窗）。
const DETAIL_PAGE_SIZE = 8;
// EXPIRING_DAYS 面板「临期」标记的**默认**展示窗口（自然日）。
// 由后端 state.expiring_days 覆盖（1/2/7，设置里可选）；缺省 1 = 今日到期。
// 它只影响展示：① 汇总条/卡片的「临期 X」；② 明细里的红色「临期」章。
// 2026-10-20 起的 R112 曾把它固定成 1 且删掉设置项，导致「明早 05:47 到期」
// （剩 20.8h，按自然日归明日）一天里大部分时间不显示临期；R112b 恢复为可配，
// 口径与运行统计三桶一致（1=今日到期，2=今日+明日，7=7 日内到期）。
const EXPIRING_DEF = 1;
let EXPIRING_DAYS = EXPIRING_DEF;
// setExpiringDays 应用后端下发的口径（只认 1/2/7，其它一律当默认）。
function setExpiringDays(n) {
  EXPIRING_DAYS = (n === 1 || n === 2 || n === 7) ? n : EXPIRING_DEF;
}
// expiringLabel 口径的中文说明（tooltip / 侧栏文案单一来源）。
function expiringLabel(n) {
  if (n === 2) return "2 个自然日（今日+明日，次日 00:00 失效算今日）";
  if (n === 7) return "7 个自然日（含今日，次日 00:00 失效算今日）";
  return "今日到期（次日 00:00 失效算今日）";
}
let detailCache = {};
// detailState 当前浮窗的展示状态：{uid, page}。
let detailState = null;
// detailOpenSeq 打开序号：快速连点两个账号时，只让「最后一次点击」的响应上屏。
// 取代了 hover 版靠 detailTimer 的竞态守卫（点击式没有「等待期间鼠标移开」这回事）。
let detailOpenSeq = 0;

// closeCreditDetail 关闭浮窗（唯一的关闭入口，X / 点外部 / Esc / 切 tab 都走它）。
function closeCreditDetail() {
  const tip = $("creditTip");
  if (tip) tip.style.display = "none";
  detailOpenSeq++; // 让在途的明细请求失效，避免关掉后又被异步回调弹出来
}

// bindCreditDetailDismiss 绑定浮窗的外部关闭路径（绑定一次）。
// 为什么用 document 级委托而不是给每个入口挂 handler：浮窗与卡片都是动态重建的，
// 委托不受重建影响——这正是旧 hover 实现的失效根源（元素换掉后监听器一起消失）。
function bindCreditDetailDismiss() {
  document.addEventListener("click", (e) => {
    const tip = $("creditTip");
    if (!tip || tip.style.display === "none") return;
    // 归属判定必须用事件传播路径（composedPath），不能用 e.target.closest：
    // showCreditDetail → syncCreditsFromDetail 会在本次派发途中重写积分格 innerHTML，
    // 把被点的 SPAN 从 DOM 摘掉；detached 节点的 closest() 恒为 null，
    // 会让「点另一个账号的标签」被误判成「点外部」而把刚打开的浮窗关掉。
    // composedPath 在派发时就已固化，不受中途 DOM 替换影响。
    const path = e.composedPath ? e.composedPath() : [];
    const inPath = (pick) => path.some((n) => n instanceof Element && pick(n));
    if (inPath((n) => n.getAttribute("data-close-credit-tip") === "1")) { closeCreditDetail(); return; }
    if (path.includes(tip) || tip.contains(e.target)) return;          // 浮窗内部（含翻页）不关
    if (inPath((n) => n.classList.contains("acct-credits"))) return;   // 点另一个账号的标签 = 切换，不关
    closeCreditDetail();                                               // 其余任何位置都关
  });
  // Esc 关闭：与其它弹层（设置/帮助/查找模型）的键盘行为一致
  document.addEventListener("keydown", (e) => { if (e.key === "Escape") closeCreditDetail(); });
}

async function showCreditDetail(e, uid) {
  // e（内联 onclick 传入的 event）刻意只作占位：浮窗位置由 CSS 固定（水平居中、距顶 12vh），
  // 不需要锚定元素。**不要**在这里取 `e.currentTarget` —— 它在下面第一个 `await` 之后恒为
  // null（事件派发早已结束），留着只会误导后来者（2026-10-17 清理掉一处这样的死代码）。
  const seq = ++detailOpenSeq; // 本次打开的身份；被更晚的打开或关闭动作作废时不再上屏

  // 切换到另一个账号时重置页码；同一账号重复点击保留原页码。
  const page = (detailState && detailState.uid === uid) ? detailState.page : 0;

  let d = detailCache[uid];
  if (!d) {
    try {
      d = await api("/api/account/resource_detail", { uid });
      // 竞态守卫：等待接口期间用户又点了别的账号 / 关闭了浮窗 → 本次结果作废。
      if (seq !== detailOpenSeq) return;
      detailCache[uid] = d;
      syncCreditsFromDetail(uid, d);
    } catch (err) {
      // 不再静默 return：接口失败以前什么都不显示，用户完全不知道发生了什么事。
      // 后端对 oczen / kilo / 自定义渠道直接 400（「无积分，不适用」），其余是网络/
      // 上游错误——两类都必须把原因摆到用户面前（浮窗 + toast 双通道：
      // 浮窗贴在被点的位置、常驻；toast 兜住浮窗可能被下一次点击关掉的情形）。
      if (seq !== detailOpenSeq) return;
      const msg = (err && err.message) ? err.message : "积分明细获取失败";
      renderCreditTipNotice(msg);
      toast(`积分明细获取失败：${msg}`);
      return;
    }
  }
  // 同理：请求成功但一件明细都没有（渠道没下发条目）也必须给出可见解释，不再静默返回。
  if (!d || !d.items || !d.items.length) {
    renderCreditTipNotice("该账号暂无可展示的积分明细（上游未下发条目）。");
    return;
  }

  let tip = $("creditTip");
  if (!tip) {
    tip = document.createElement("div");
    tip.id = "creditTip";
    tip.className = "credit-tip";
    document.body.appendChild(tip);
  }

  // 位置由 CSS 固定（水平居中、距顶 12vh）：不再跟着被点卡片算 left/top，
  // 这样后台重渲染、滚动都不会让浮窗跑偏，也避免窄屏越界。
  detailState = { uid, page };
  renderCreditDetail();
  tip.style.display = "block";
}

// syncCreditsFromDetail 把卡片与汇总条的积分数字回写成明细响应的同源代码。
// 顶层原本是 pool 快照（仅刷新事件/30min 自动循环更新），明细是 hover 实时值，
// 区间内消耗会让「同屏两个数字对不上」；后端 ResourceDetail 现已把同一响应回写
// pool 快照，前端这里再把卡片与汇总条改为同源——弹层展开那一刻全屏数字一致。
// 只改展示状态与对应 DOM，不重请求、不全量重绘（全量重绘会替换正在 hover 的
// 卡片节点，tooltip 锚点与鼠标事件会丢）。
function syncCreditsFromDetail(uid, d) {
  const a = (state.accounts || []).find((x) => x.uid === uid);
  if (!a || a.credits_na) return;
  a.credits = d.usable_remain || 0;
  a.unusable_credits = d.unusable_remain || 0;
  a.expiring_credits = d.expiring_remain || 0;
  a.credits_stale = false;
  const cell = document.querySelector(`.acct-credits[data-uid="${uid}"]`);
  // 列表模式积分格是两行制（票 03）：回写必须与当前视图同构，否则一次「刷新积分」
  // 就会把列表行打回卡片式单行（单位/角标挤回数字旁）。
  if (cell) cell.innerHTML = acctView === "list" ? creditsTextRow(a) : creditsText(a);
  renderSummary();
}

// renderCreditTipNotice 在浮窗里显示一条可见提示（替代「静默什么都不发生」）。
// 为什么必须用浮窗而不用 toast：toast 3 秒后消失且位置在页面底部，用户点的是卡片上的
// 某个数字，反馈必须出现在「他刚点的那个地方」，否则容易被当成没反应。
// 提示条沿用浮窗壳子（关闭按钮/点外部/Esc 全部照常），只是正文换成一行说明。
function renderCreditTipNotice(msg) {
  let tip = $("creditTip");
  if (!tip) {
    tip = document.createElement("div");
    tip.id = "creditTip";
    tip.className = "credit-tip";
    document.body.appendChild(tip);
  }
  tip.innerHTML = `<div class="detail-head">`
    + `<span class="detail-count"></span>`
    + `<span class="detail-pager"></span>`
    + `<span class="detail-title">积分明细</span>`
    + `<button type="button" class="detail-close" data-close-credit-tip="1" title="关闭" aria-label="关闭积分明细">✕</button>`
    + `</div><div class="detail-empty">${esc(msg)}</div>`;
  tip.style.display = "block";
}

// renderCreditDetail 按 detailState 重绘 tooltip（含分页控件与可用/不可用小计）。
function renderCreditDetail() {
  const tip = $("creditTip");
  if (!tip || !detailState) return;
  const d = detailCache[detailState.uid];
  // 空明细不能静默 return：此前这里直接返回，用户点了积分数字后浮窗不出现也没有任何解释
  // （典型：渠道有积分但没有下发条目、或该账号额度桶为空）。改为在浮窗里说明。
  if (!d || !d.items || !d.items.length) {
    renderCreditTipNotice("该账号暂无可展示的积分明细（上游未下发条目）。");
    return;
  }

  const items = d.items.slice();
  // 临期判定与后端 provider.ExpireWithinDays 同口径：**自然日**（窗口内到期）。
  // 判据 = 失效时刻 - 零点宽限 所属自然日 ≤ 今天 + (days-1) 天（次日 00:00 失效算今日）。
  // 窗口由设置项选出（state.expiring_days，1/2/7），与后端 provider.ExpireWithinDays
  // 逐位同口径（今天算第 1 天：days=1 只含今天）。
  const expDays = EXPIRING_DAYS;
  // expireInstantUtc 失效时刻的真实 UTC 毫秒，与后端 provider.ExpireInstant 同口径：
  //   日期粒度（YYYY-MM-DD）= 该日全天可用 ⇒ **次日 00:00（UTC+8）**才失效；
  //   RFC3339 = 精确时刻（如 gemini 的配额窗口重置、workbuddy 的 CycleEndTime）。
  // 解析不出返回 null（该条目无到期信息）。旧实现用 split("-") + Number()，遇到
  // RFC3339 会得到 NaN 静默退化，故统一收口到这里。
  const EXPIRE_MIDNIGHT_GRACE_MS = 5 * 60 * 1000; // 与后端 expireMidnightGrace 同值
  const expireInstantUtc = (s) => {
    if (!s) return null;
    const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(s);
    // 纯日期：该日全天可用 ⇒ 次日零点失效（后端 ExpireInstant 的 t.AddDate(0,0,1)）
    if (m) return Date.UTC(+m[1], +m[2] - 1, +m[3] + 1) - 8 * 3600 * 1000;
    const t = Date.parse(s);
    return Number.isNaN(t) ? null : t;
  };
  // 失效时刻所属「自然日」的 UTC 毫秒（已扣零点宽限）：次日 00:00:03 归前一天。
  const expireDayUtc = (s) => {
    const ms = expireInstantUtc(s);
    if (ms === null) return null;
    const d = new Date(ms - EXPIRE_MIDNIGHT_GRACE_MS + 8 * 3600 * 1000);
    return Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate()) - 8 * 3600 * 1000;
  };
  const nowCst = new Date(Date.now() + 8 * 3600 * 1000);
  const todayUtc = Date.UTC(nowCst.getUTCFullYear(), nowCst.getUTCMonth(), nowCst.getUTCDate()) - 8 * 3600 * 1000;
  // 临期：失效自然日 ≤ 今天 + (expDays-1) 天（含），且尚未失效
  const isExpiring = (s) => {
    const day = expireDayUtc(s), inst = expireInstantUtc(s);
    if (day === null || inst === null) return false;
    if (inst <= Date.now()) return false;
    return day <= todayUtc + (expDays - 1) * 24 * 3600 * 1000;
  };
  // 排序：临期（可消耗、有剩余、窗口内到期）→ 可用 → 已用完/不可用/仅展示垫底；组内按到期日升序。
  const expUtcOf = (it) => {
    const ms = expireInstantUtc(it.expire_at);
    return ms === null ? Infinity : ms;
  };
  const groupOf = (it) => (it.usable && it.remain > 0) ? (isExpiring(it.expire_at) ? 0 : 1) : 2;
  items.sort((a, b) => groupOf(a) - groupOf(b) || expUtcOf(a) - expUtcOf(b));
  const pages = Math.max(1, Math.ceil(items.length / DETAIL_PAGE_SIZE));
  const page = Math.min(Math.max(0, detailState.page), pages - 1);
  detailState.page = page;
  const slice = items.slice(page * DETAIL_PAGE_SIZE, (page + 1) * DETAIL_PAGE_SIZE);

  // 有效期列仅当上游确实下发了到期时间时才出现——渠道未返回则不显示该列，
  // 避免一列全空或把「无到期信息」误读成「永不过期」。
  const hasExpiry = items.some((it) => it.expire_at);

  // 头部：翻页器在顶部居中，标题与条数分列两端（用户方案：翻页不跨出浮窗）。
  let html = `<div class="detail-head">`;
  html += `<span class="detail-count">共 ${items.length} 条</span>`;
  if (pages > 1) {
    html += `<span class="detail-pager">`;
    html += `<span class="detail-pg${page === 0 ? " off" : ""}" data-pg="${page - 1}">‹</span>`;
    html += `<span class="detail-pg-info">${page + 1} / ${pages}</span>`;
    html += `<span class="detail-pg${page >= pages - 1 ? " off" : ""}" data-pg="${page + 1}">›</span>`;
    html += `</span>`;
  }
  // 标题随计量单位切换：token 渠道不叫「积分明细」（避免把 token 数当积分读）。
  // ⚠️ 账号必须由 detailState.uid 取（本函数的单一数据源）：`uid` 是 showCreditDetail 的
  // **形参**，不在本函数作用域内。此处曾写成 `x.uid === uid` ⇒ ReferenceError: uid is not
  // defined，抛在下面的 `tip.innerHTML = html` 之前 ⇒ 浮窗 display:block 但内容为空，
  // 用户看到的就是「点积分数字什么都不出现」（发布级回归，由 scripts/ui-static-check.mjs 锁死）。
  const detailAcct = (state.accounts || []).find((x) => x.uid === detailState.uid);
  const detailIsToken = !!(detailAcct && detailAcct.credits_unit === "token");
  // 标题随计量单位与渠道术语切换：token 渠道不叫「积分明细」（避免把 token 数当积分读）；
  // ModelScope 站内叫「魔粒」，标题也跟它（credits_term 是后端唯一真源）。
  const detailTitle = detailIsToken ? "Token 额度明细" : `${creditTermWord(creditTermOf(detailAcct))}明细`;
  html += `<span class="detail-title">${detailTitle}</span>`;
  // 关闭按钮：桌面与触屏共用同一入口（触屏没有 hover，只能靠显式按钮）
  html += `<button type="button" class="detail-close" data-close-credit-tip="1" title="关闭" aria-label="关闭积分明细">✕</button>`;
  html += `</div>`;
  html += `<div class="detail-table-wrap"><table class="detail-table"><thead><tr><th>套餐</th><th>总额</th><th>已用</th><th>剩余</th>`;
  if (hasExpiry) html += `<th>有效期</th>`;
  html += `</tr></thead><tbody>`;
  for (const it of slice) {
    // 不可用额度整行淡显 + 角标，与可用额度区分开（如 TraeWork 的官方客户端专用池）。
    let cls = it.usable ? "" : ' class="detail-unusable"';
    let tag = "";
    if (!it.usable) {
      tag = '<span class="detail-tag" title="该额度仅供官方客户端使用，本工具无法消耗">不可用</span>';
    } else if (it.unit === "token") {
      // Token 计量（ZCode 的额度桶、MonkeyCode 的每日 Token 额度）：明示单位，不计入积分合计。
      tag = '<span class="detail-tag" title="以 token 计量，不计入积分合计">tokens</span>';
    } else if (it.info_only) {
      // 其它「单位与积分不同」的展示型条目：展示但不计入合计。
      tag = '<span class="detail-tag" title="单位与积分不同，仅作展示，不计入合计">仅展示</span>';
    }
    // 临期条目（可消耗且有剩余、窗口内到期，与后端 ExpiringWithin 余额口径一致）：
    // 整行淡红底 + 到期日红字 + 临期红章；已用完（remain=0）不标临期，避免与汇总口径打架。
    let expCell = "-", expCellCls = "";
    if (it.usable && it.remain > 0 && it.expire_at) {
      const expUtc = expireInstantUtc(it.expire_at);
      if (expUtc !== null) {
        if (isExpiring(it.expire_at)) {
          expCell = `${esc(it.expire_at)}<span class="detail-exp-tag" title="${esc(expiringLabel(expDays))}，选号时优先消耗">临期</span>`;
          expCellCls = ' class="detail-exp"';
          cls = ' class="detail-exp-row"';
        } else {
          expCell = esc(it.expire_at);
        }
      } else {
        expCell = esc(it.expire_at);
      }
    }
    // Token 条目用紧凑单位显示（上亿数字直接铺开会撑破表格）。
    const cellNum = (v) => (it.unit === "token" ? fmtTokens(v) : v);
    // 负数余额（DeepAI 的 Theos 可为负 = 已超额）：红字如实展示，不夹 0。
    const numCell = (v) => (Number(v) < 0 ? `<span class="credit-neg">${cellNum(v)}</span>` : cellNum(v));
    // 原始数值串（后端 ResourceItem.raw）：四舍五入后与官网小数对不上时，靠 tooltip 对上。
    const rawTitle = it.raw ? ` title="上游原始值：${esc(it.raw)}"` : "";
    html += `<tr${cls}><td${rawTitle}>${esc(it.name)}${tag}</td><td>${numCell(it.total)}</td><td>${numCell(it.used)}</td><td>${numCell(it.remain)}</td>`;
    if (hasExpiry) html += `<td${expCellCls}>${expCell}</td>`;
    html += `</tr>`;
  }
  html += `</tbody></table></div>`;

  // 小计行：只在确实存在不可用额度时才拆开展示，否则保持单数字（不制造无意义的 0）。
  const usable = d.usable_remain || 0;
  const unusable = d.unusable_remain || 0;
  html += `<div class="detail-sum">`;
  html += `<span>可用 <b>${usable}</b></span>`;
  if (unusable > 0) html += `<span class="detail-sum-unusable">不可用 <b>${unusable}</b></span>`;
  html += `</div>`;
  tip.innerHTML = html;
  tip.style.display = "block";

  // 翻页：只改状态重绘，不重新请求接口。关闭路径由 bindCreditDetailDismiss 统一接管。
  tip.querySelectorAll(".detail-pg").forEach((btn) => {
    if (btn.classList.contains("off")) return;
    btn.onclick = (ev) => {
      ev.stopPropagation();
      const target = Number(btn.dataset.pg);
      if (Number.isFinite(target)) { detailState.page = target; renderCreditDetail(); }
    };
  });
}

// ---------- 渲染 ----------
function render() {
  renderTopbar();
  syncAcctViewSeg();
  renderSummary();
  renderAccounts();
  applyAcctFilter();
  refreshTabBalances();
  renderTimes();
}

// renderTopbar 顶栏 API 地址渲染：
// - 监听 127.0.0.1/localhost → 原样显示；
// - 监听 0.0.0.0/::/空（所有网卡）→ 显示局域网 IP（lan_ip），客户端可跨机接入；
//   取不到局域网 IP 时兑底 127.0.0.1；
// - 其他自定义地址 → 原样显示。
// 此前 0.0.0.0 被硬换成 127.0.0.1，局域网客户端复制到的是本机环回地址，无法跨机接入。
function renderTopbar() {
  $("ver").textContent = "v" + state.version;
  $("serverLine").textContent = state.running ? "服务运行中" : "服务未启动";
  $("aboutVer").textContent = state.version;

  const wildcard = state.listen_host === "0.0.0.0" || state.listen_host === "" || state.listen_host === "::";
  const host = wildcard ? (state.lan_ip || "127.0.0.1")
    : (state.listen_host === "localhost" ? "127.0.0.1" : state.listen_host);
  const apiURL = `http://${host}:${state.listen_port}/v1`;
  $("apiAddr").querySelector(".val").textContent = apiURL;
  // 监听所有网卡时提示真实含义（避免误导为仅本机可用）
  $("apiAddr").title = wildcard
    ? `监听 0.0.0.0（所有网卡），局域网可用；点击复制`
    : "点击复制地址";

  const key = state.api_key;
  const keyEl = $("apiKeyDisplay");
  const keyVal = keyEl.querySelector(".val");
  if (key === "") {
    keyVal.textContent = "（无鉴权）";
    delete keyEl.dataset.key;
    keyEl.title = "当前未设置 API-Key";
  } else {
    // 脱敏显示：中间省略，完整值存 data-key 供一键复制（防旁人瞟屏）
    keyEl.dataset.key = key;
    keyVal.textContent = shortKey(key);
    keyEl.title = "完整 API-Key：" + key + "；点击复制；进入设置修改";
  }
}

// 渠道显示名与 CSS 短类名（后端 group / 费率 channel 均为 provider.Kind）。
const CH_LABEL = { workbuddy: "WorkBuddyCN", workbuddyai: "WorkBuddyAI", traework: "TraeWork", traecode: "TraeCode", qoder: "Qoder", qodercn: "QoderCN", qodercom: "QoderCOM", qwenwork: "千问办公", glm: "智谱清言", monkeycode: "MonkeyCode", raccoon: "小浣熊", loomy: "Loomy", oczen: "OpenCodeZen", kilo: "Kilo", minimax: "MiniMax", lobsterai: "LobsterAI", zcode: "ZCode", gemini: "Gemini", codearts: "CodeArts", deepai: "DeepAI Code", cline: "Cline", officeace: "OfficeAce", comate: "WPS Comate", lingxi: "WPS 灵犀", modelscope: "ModelScope", modelscopeai: "ModelScopeAI", doubao: "豆包", chatgpt: "ChatGPT Web", teleagent: "TeleAgent" };
const CH_CLASS = { workbuddy: "wb", workbuddyai: "wbai", traework: "trae", traecode: "traecode", qoder: "qoder", qodercn: "qodercn", qodercom: "qodercom", qwenwork: "qwenwork", glm: "glm", monkeycode: "monkeycode", raccoon: "raccoon", loomy: "loomy", oczen: "oczen", kilo: "kilo", minimax: "minimax", lobsterai: "lobsterai", zcode: "zcode", gemini: "gemini", codearts: "codearts", deepai: "deepai", cline: "cline", officeace: "officeace", comate: "comate", lingxi: "lingxi", modelscope: "modelscope", modelscopeai: "modelscopeai", doubao: "doubao", chatgpt: "chatgpt", teleagent: "teleagent" };
const chLabel = (k) => CH_LABEL[k] || k;
const chClass = (k) => CH_CLASS[k] || "custom";
// ---------- 图表配色：与徽章同源，但保证同图任意两条线颜色可辨 ----------
// 自定义渠道无品牌色，多个自定义渠道若共用 --ch-custom 会完全撞色，故按
// 「在 state.custom_channels 里的序号」用黄金角均分色相（不绑品牌色）。
// 不用固定长度色池：色池在渠道数超过池长时必然撞色，哈希取模也可能让少量
// 渠道就落进同一桶。黄金角（137.508°）保证任意数量下相邻序号色相间隔最大；
// 明度从 42% 往下压到白字对比 ≥4.5（黄/绿色相天然更亮，需压更多）。
// ⚠️ 这些色只保证**彼此**可辨，与内建 --ch-* 色板存在 ΔE2000 < 7 的近邻
//   （前几个序号恰好贴着 officeace / cline / traecode / minimax），同图出现时
//   仍可能混淆 —— 内建色板改色后需重新核对这一交叉。
const CUSTOM_GOLDEN_ANGLE = 137.508;
const _customColorCache = {};
function relLuminance(hex) {
  const v = [1, 3, 5].map((i) => parseInt(hex.substr(i, 2), 16) / 255)
    .map((c) => (c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4)));
  return 0.2126 * v[0] + 0.7152 * v[1] + 0.0722 * v[2];
}
function customChannelColor(k, list) {
  // list 显式传入用于「自定义渠道编辑弹窗」：那里渲染的是 editCustomChannels（未保存的
  // 新渠道也在里面），不能读 state.custom_channels —— 否则新渠道一律 idx=0、全同色。
  const arr = list || (state && state.custom_channels) || [];
  const found = arr.findIndex((c) => c && c.name === k);
  const idx = found < 0 ? arr.length : found;
  // 缓存键必须带 idx：按序号取色，删/调序后同名渠道的色号会变，
  // 只按渠道名缓存会返回过期颜色（两个渠道撞色且与列表序号对不上）。
  const ck = `${k}#${idx}`;
  if (_customColorCache[ck]) return _customColorCache[ck];
  const hue = (idx * CUSTOM_GOLDEN_ANGLE) % 360;
  // 明度从 42% 逐级下压，直到白字对比 ≥4.5（黄/绿最亮，要压到 28% 左右）
  let hex = hslToHex(hue, 78, 42);
  for (let l = 42; l >= 22; l--) {
    hex = hslToHex(hue, 78, l);
    if (1.05 / (relLuminance(hex) + 0.05) >= 4.5) break;
  }
  return (_customColorCache[ck] = hex);
}
const _chColorCache = {};
function chColor(k, list) {
  if (isCustomGroup(k) || (list && list.some((c) => c && c.name === k))) {
    return customChannelColor(k, list);
  }
  const cls = CH_CLASS[k] || "custom";
  if (_chColorCache[cls]) return _chColorCache[cls];
  let v = "";
  try { v = getComputedStyle(document.documentElement).getPropertyValue(`--ch-${cls}`).trim(); } catch (e) { /* ignore */ }
  return (_chColorCache[cls] = v || "#6366f1");
}

// chBadge 渠道徽章的唯一渲染入口（R99）：
//   底色一律取 chColor()，与折线图 series 同源——两处不可能漂移。
//   内建渠道的 chColor() 读 --ch-<类名>（CSS 里仍有 .badge.x 做无 JS 兜底），
//   自定义渠道读 customChannelColor() 的黄金角自适应色，故必须内联 background
//   （否则它们全共用 .badge.custom 的单一革蓝，与图上颜色对不上）。
// ⚠️ 全仓只此一处拼 badge 的 class 与底色：手写 `<span class="badge x">` 会让
//   自定义渠道退回 .badge.custom、并让 applyAcctFilter 的类名反查失效。
function chBadge(k, list) {
  return `<span class="badge ${chClass(k)}" style="background:${chColor(k, list)}">${esc(chLabel(k))}</span>`;
}
// varyColor 同渠道第 i（0 起）个系列做颜色变体，避免同渠道多条线同色：
// 明度阶梯 +14/-14/+28/-28... 封顶在 [22,78]；封顶后转色相偏移（每档 ±18°）继续拉开。
function hexToHsl(hex) {
  const n = parseInt(hex.slice(1), 16);
  const r = ((n >> 16) & 255) / 255, g = ((n >> 8) & 255) / 255, b = (n & 255) / 255;
  const mx = Math.max(r, g, b), mn = Math.min(r, g, b), l = (mx + mn) / 2;
  if (mx === mn) return { h: 0, s: 0, l: l * 100 };
  const d = mx - mn, s = l > 0.5 ? d / (2 - mx - mn) : d / (mx + mn);
  let h = mx === r ? (g - b) / d + (g < b ? 6 : 0) : mx === g ? (b - r) / d + 2 : (r - g) / d + 4;
  return { h: h * 60, s: s * 100, l: l * 100 };
}
function hslToHex(h, s, l) {
  const f = (n) => {
    const k2 = (n + h / 30) % 12;
    const a = (s / 100) * Math.min(l / 100, 1 - l / 100);
    const c = l / 100 - a * Math.max(-1, Math.min(k2 - 3, Math.min(9 - k2, 1)));
    return Math.round(c * 255).toString(16).padStart(2, "0");
  };
  return `#${f(0)}${f(8)}${f(4)}`;
}
function varyColor(hex, i) {
  if (!i || !/^#[0-9a-fA-F]{6}$/.test(hex)) return hex;
  const { h, s, l } = hexToHsl(hex);
  const k = Math.ceil(i / 2), dir = i % 2 ? 1 : -1;
  const lRaw = l + k * 14 * dir;
  const l2 = Math.min(78, Math.max(22, lRaw));
  const hShift = (lRaw < 22 || lRaw > 78) && k >= 2 ? k * 18 * dir : 0;
  return hslToHex(((h + hShift) % 360 + 360) % 360, s, l2);
}
// 不支持显式签到（手动按钮）的渠道：
// WorkBuddy 国际版不提供手动签到，而是自动对话保活领日活奖励；
// 千问办公无签到活动；OpenCodeZen 与 Kilo 是免密渠道，
// 无账号概念（也无积分）。
// 小浣熊已实现签到（setting_info 触发每日积分落账，见 internal/raccoon/checkin.go），支持手动按钮。
// MonkeyCode 已实现签到（POST {console}/api/v1/users/wallet/checkin，见 internal/monkeycode/checkin.go），
// 故**不在**本名单内：它要有手动按钮，也要参与批量签到。
// Loomy 同样已实现签到（宠物每日打工奖励，见 internal/loomy/checkin.go），故也在名单外。
// 注意：Loomy 的奖励判据是「当日有效对话轮次」（上游算），未在官方客户端用过该账号时
// 领取结果会是「未达档位」——那是如实状态，不是按钮坏了。
const NO_EXPLICIT_CHECKIN = new Set(["workbuddyai", "qwenwork", "oczen", "kilo", "zcode", "gemini", "cline", "comate", "chatgpt", "deepai"]);
const noExplicitCheckin = (g) => NO_EXPLICIT_CHECKIN.has(g) || isCustomGroup(g); // 自定义渠道无签到活动（R66）
// isCustomGroup 该分组是否为用户自定义 OpenAI 兼容渠道（R66）。
// 以 state.custom_channels（后端 /api/state 下发，保存即热更新）为准，勿在前端另维护一份。
const isCustomGroup = (g) => !!(state && (state.custom_channels || []).some((c) => c && c.name === g));
// hasNoCredits 该分组是否无积分概念：内建 NA 名单 ∪ 动态自定义渠道。与后端 creditsNAKind 同口径。
const hasNoCredits = (g) => NO_CREDITS_BUILTIN.has(g) || isCustomGroup(g);
// 导入型渠道：凭据由本机已登录的官方客户端提供，没有浏览器登录流程（见 internal/app/import_local.go）。
const IMPORT_LOCAL_CHANNELS = new Set(["monkeycode", "raccoon", "loomy", "officeace"]);
const isImportLocal = (ch) => IMPORT_LOCAL_CHANNELS.has(ch);
// 支持「网页版自动登录」的渠道：后端拉起独立 profile 的浏览器，用户在网页里登录，
// 后端经 CDP 捕获凭据（小浣熊：Cookie 里的 xhx_token）。
// 小浣熊两个集合都命中 —— 弹窗里同时给「网页版登录」与「从客户端导入」两个动作。
// Loomy 也两个集合都命中，但机制不同：**不**拉浏览器、**不**用 CDP 捕获，而是起一个
// 127.0.0.1 的本机登录引导页（手机号 + 短信验证码），由前端 window.open 打开
// （见 internal/login_loomy）。故文案需按渠道区分，不能套用小浣熊那段。
// WPS 灵犀同走 CDP 捕获（internal/login_lingxi）：主按钮浏览器自动登录，
// 等价入口「粘贴 wps_sid」保留在 promptLogin 的 lingxi 分支（弹 lingxiOverlay）。
const WEB_LOGIN_CHANNELS = new Set(["raccoon", "loomy", "lingxi", "teleagent"]);
const hasWebLogin = (ch) => WEB_LOGIN_CHANNELS.has(ch);
// 粘贴凭据型渠道：没有浏览器登录编排，凭据由用户从官方站点自行创建后粘贴进来。
// Cline：app.cline.bot → 注册账号 → Account / API Keys 建 sk_ Key（见 internal/cline）。
// Comate：WPS 账号 → 浏览器登录 www.wps.cn → 复制 Cookie 里的 wps_sid（见 internal/comate）。
// Lingxi 的粘贴入口在 promptLogin 特例里（同 Comate 一样不占这个名单）。
const PASTE_KEY_CHANNELS = new Set(["cline", "comate"]);
const isPasteKey = (ch) => PASTE_KEY_CHANNELS.has(ch);
// 无手动签到渠道的状态文案：每个在 NO_EXPLICIT_CHECKIN 里的渠道都要有一条
// （漏写就落兜底的「无签到」，把「每日积分自动发放」说成「不支持」）。
const NO_CHECKIN_TAG = {
  workbuddyai: "自动领日活奖励",
  qwenwork: "每日自动发放", // 积分由服务端 00:00 被动发放，无领取动作
  oczen: "不支持",
  kilo: "不支持",
  zcode: "不支持",
  gemini: "不支持",
  cline: "无签到",
  comate: "无签到",
  chatgpt: "无签到",
  // DeepAI 的「签到」是 /theos 探测的副作用（回传上一轮 nonce），没有独立动作，
  // 也没有可读的签到状态 ⇒ 灰标而非红/绿。
  deepai: "随探针自动签到",
};
const noCheckinText = (g) => NO_CHECKIN_TAG[g] || "无签到";
// 无积分概念的渠道（匿名通道）：积分区域显示「不适用」，并隐藏刷新积分/明细入口。
// 内建名单只有 oczen/kilo/cline；自定义渠道（R66）同样无积分，但渠道名是用户配置的、
// 运行期可增删，故运行时以后端下发的 custom_channels 动态判定（isCustomGroup）。
// ⚠️ ModelScope 两区**已移出**：票 01 的探针实测魔粒余额在主站
// （/openapi/v1/magicubes/balance，同一枚 ms- token 直接可读），
// 「上游只有 token 用量、没有余额端点」已被推翻 ⇒ 两区显示真实魔粒。
const NO_CREDITS_BUILTIN = new Set(["oczen", "kilo", "cline", "chatgpt"]);
// 虚拟账号渠道：没有账号概念（oczen 匿名通道 / kilo 免费池），卡片只留 🔒 静态指示，
// 不可停用/删除/改名（后端 RemoveAccount/DisableAccount 也硬拒）。
// 与 NO_CREDITS_BUILTIN 是**两个维度**：cline 属「无积分但可删可停」，
// 故不得用「无积分」推导「固定账号」（R130 修正）。
const VIRTUAL_ACCOUNTS = new Set(["oczen", "kilo"]);
// isVirtualAcct 「默认收起」（R103）的判据：只看是否虚拟账号，不看 credits_na。
// 两者正交——credits_na 表达「上游没有余额接口」，虚拟账号表达「账号不是用户添加的」，
// 而收起只该压掉后者（用户没有添加动作、永远存在的匿名通道）。
// 曾拿 credits_na 当收起判据，结果用户粘完 wps_sid / cline key 后卡片带 hidden，
// 表现为「账号没刷出来」（comate、cline、自定义渠道全中招）。
const isVirtualAcct = (a) => VIRTUAL_ACCOUNTS.has(String((a && a.group) || "workbuddy"));
const isVirtualCh = (g) => VIRTUAL_ACCOUNTS.has(String(g || "workbuddy"));
// 支持跳转登录编排的渠道：登录态失效时卡片显示 ⟳ 重新登录入口（#134）。
// officeace 一并纳入（2026-10-17）：它除了「登录态失效」，还有「缺 refresh_token」
// 这种**不能自愈**的形态（客户端导入只拿得到不过期的网关 Basic），此时同样只能重新登录
// 才能恢复积分/签到 —— 徽标与 ⟳ 入口由同一处逻辑驱动（见 renderAccounts 的 needRelogin）。
// Lingxi 纳入（灵犀登录态失效可 ⟳ 重登：CDP 自动登录流 login_lingxi）。
const RELOGIN_CHANNELS = new Set(["workbuddy", "workbuddyai", "traework", "qoder", "qodercn", "qodercom", "qwenwork", "raccoon", "officeace", "lingxi", "modelscope", "modelscopeai", "chatgpt", "teleagent"]);
// ChatGPT Web：粘贴型渠道（Cookie 族 + Authorization），重登入口 = 同一个粘贴弹层。
// 登录态失效（401 not_login）是**可自愈标记**（R76/R96），用户重贴凭据即可恢复 ——
// 不放进 RELOGIN_CHANNELS 的话卡片上连 ⟳ 都不出现，账号就只有「删了重加」一条路。
// ModelScope 两区：粘贴型渠道（"ms-" Access Token），登录入口 = 同一个 token 粘贴层。
// 两区是**独立服务**、token 不通用 ⇒ 弹层按渠道切换区域文案与提交端点，绝不用一个池兼容两区。
const MODEL_SCOPE_CHANNELS = new Set(["modelscope", "modelscopeai"]);
const isModelScopeCh = (ch) => MODEL_SCOPE_CHANNELS.has(String(ch || ""));

// creditsText 账号卡片的积分文案。
// 拆成「可用 / 不可用 / 临期」三个数字：渠道（如 TraeWork）会下发官方客户端专用的
// 额度池，对本工具是看得见用不了的，混进一个数字会让人误判可用余额；
// 临期是可消耗余额中 24h 内（到期日≤明天）到期的部分，提示优先消耗。
// 不可用仅在 >0 时显示；临期同理，凭空多个灰/红 0 很吵。
// 旧版本 state 文件（v2.2.0 及之前，无 unusable 字段）读入后 credits_stale=true，
// 此时不把旧值当真值，改显示「待刷新」；自动刷新首刷成功后即变回真实拆分。
// fmtTokens Token 数格式化：这类数字动辄上亿，直接铺开会撑破卡片与汇总条，
// 故用中文紧凑单位（万/亿）显示；完整语义靠 title 说明。
function fmtTokens(n) {
  n = Number(n) || 0;
  const trim = (s) => s.replace(/\.?0+$/, "");
  if (Math.abs(n) >= 1e8) return trim((n / 1e8).toFixed(2)) + "亿";
  if (Math.abs(n) >= 1e4) return trim((n / 1e4).toFixed(2)) + "万";
  return n.toLocaleString("zh-CN");
}

// creditTermOf / creditTermWord 渠道级**显示术语**（后端 credits_term 是唯一真源）：
// ModelScope 站内把积分叫「魔粒」，面板文案需要跟着它，但计量口径仍是积分
// （credits_unit 保持空串、并入积分合计与折线图）。**不在前端维护渠道名单**。
const creditTermOf = (a) => (a && a.credits_term) || "";
const creditTermWord = (t) => t || "积分";

// creditParts 积分文案的**语义分解**（卡片 / 列表共用的唯一判据来源）：
// 五条触发条件（不适用 / 待刷新 / token / 数字 / 临期 / 不可用）只在这里判一次，
// 两种视图各自拼装自己的 DOM 结构（卡片单行、列表两行，票 03），避免各写一份判据漂移。
// 返回 {kind:"na"|"stale"} 或 {kind:"num", isToken, num, expiring, unusable}；
// expiring/unusable 为 0 表示「无该角标」（与既有「>0 才显示」的口径一致）。
function creditParts(a) {
  if (a.credits_na) return { kind: "na" };
  if (a.credits_stale) return { kind: "stale" };
  const isToken = a.credits_unit === "token";
  return {
    kind: "num",
    isToken,
    term: creditTermOf(a),
    num: isToken ? fmtTokens(a.credits) : a.credits,
    // neg 负数余额（DeepAI 的 Theos 可为负 = 已超额）：如实展示，不夹 0、不改写，
    // 只在渲染层加红字与说明（免费模型不受影响，这一点必须写在 tooltip 里）。
    neg: !isToken && (Number(a.credits) || 0) < 0,
    expiring: (a.expiring_credits || 0) > 0
      ? (isToken ? fmtTokens(a.expiring_credits) : a.expiring_credits) : 0,
    unusable: (!isToken && (a.unusable_credits || 0) > 0) ? a.unusable_credits : 0,
  };
}

// creditsText 卡片模式的积分文案（单行）。输出与升级前**逐字一致**（D3：卡片形态零变化），
// 故这里只把原本内联的判据换成 creditParts 的数据。
function creditsText(a) {
  const p = creditParts(a);
  if (p.kind === "na") return `<span class="credit-na" title="该渠道无积分概念">不适用</span>`;
  if (p.kind === "stale") return `<span class="credit-stale" title="余额口径已过期（旧版本状态文件），正在自动刷新…">待刷新</span>`;
  // Token 计量渠道（credits_unit="token"，如 ZCode）：同一位置改显示 **Token 计数**。
  // 与积分分开统计——它**不进**积分汇总合计（见 renderSummary），
  // 但保留临期角标（token 桶同样有到期时间，来自内部 ResourceItem.ExpireAt）。
  if (p.isToken) {
    let html = `<span class="credit-num">${p.num}</span>`
      + `<span title="本渠道额度以 token 计量，与积分分开统计">tokens</span>`;
    if (p.expiring) html += `<span class="credit-expiring"> (临期${p.expiring})</span>`;
    return html;
  }
  const numCls = p.neg ? "credit-num credit-neg" : "credit-num";
  const numTitle = p.neg ? ` title="余额为负：计量模型已超额不可用（免费模型不受影响）"` : "";
  let html = `<span class="${numCls}"${numTitle}>${p.num}</span><span>可用${creditTermWord(p.term)}</span>`;
  if (p.expiring) html += `<span class="credit-expiring"> (临期${p.expiring})</span>`;
  if (p.unusable) html += `<span class="credit-unusable"> (不可用${p.unusable})</span>`;
  return html;
}

// creditsTextRow 列表模式的积分文案（两行制，票 03）：第一行 = 数字 + 单位
// （或 待刷新 / 不适用 这类替代主文案），第二行 = 角标（临期 / 不可用）。
// 数字放进 .cr-num-box（右对齐 + 等宽数字），单位小字在其**外**且绝对定位（不占列宽、
// 不推移数字右缘）——与卡片共用 creditParts 判据，但结构**分开**（卡片保持单行现状）。
function creditsTextRow(a) {
  const p = creditParts(a);
  if (p.kind === "na") {
    return `<div class="cr-main"><span class="credit-na" title="该渠道无积分概念">不适用</span></div>`;
  }
  if (p.kind === "stale") {
    return `<div class="cr-main"><span class="credit-stale" title="余额口径已过期（旧版本状态文件），正在自动刷新…">待刷新</span></div>`;
  }
  const unit = p.isToken
    ? `<span class="cr-unit" title="本渠道额度以 token 计量，与积分分开统计">tokens</span>`
    : `<span class="cr-unit">可用${creditTermWord(p.term)}</span>`;
  const numCls = p.neg ? "credit-num credit-neg" : "credit-num";
  const numTitle = p.neg ? ` title="余额为负：计量模型已超额不可用（免费模型不受影响）"` : "";
  const main = `<div class="cr-main has-unit"><span class="cr-num-box"><span class="${numCls}"${numTitle}>${p.num}</span></span>${unit}</div>`;
  let badges = "";
  if (p.expiring) badges += `<span class="credit-expiring"> (临期${p.expiring})</span>`;
  if (p.unusable) badges += `<span class="credit-unusable"> (不可用${p.unusable})</span>`;
  return badges ? `${main}<div class="cr-sub">${badges}</div>` : main;
}

// 渠道汇总顺序（R142）：**直接由 CH_LABEL 派生** —— 内建渠道按显示名的 UTF-8 字节序升序，
// 与后端 provider.ChannelDisplayOrder / feeChannelOrder、面板按钮序完全同源，
// 保持「账号卡片 → 汇总条 → 费率 tab」三处看到同一个渠道顺序。
// 纯 ASCII 名字自然在前，中文显示名（千问办公 / 小浣熊 / 智谱清言）因码位高自然垫底。
// ⚠️ 不要再手写一份数组（手写必与后端漂移）；新增渠道只需补 CH_LABEL（ui-static-check
//   有 Go/JS 显示名逐项一致 + 面板按钮同序两条断言兜住）。qoder 已下线，仍在表内供存量账号兜底。
const CH_SUMMARY_ORDER = Object.keys(CH_LABEL)
  .sort((a, b) => (chLabel(a) < chLabel(b) ? -1 : chLabel(a) > chLabel(b) ? 1 : 0));

// channelSummaries 按渠道聚合账号 + 生成该渠道的摘要文案分支的**唯一**共享来源。
// 汇总条 chip 是渠道小计的唯一住所（列表模式已无分组行，R157 修订）；
// 表格不会再算第二份 —— 「渠道级数字只有一处」在结构上不可能漂移。
// ⚠️ 聚合循环与文案分支必须同处一处：只抽聚合、把每种状态的渲染分支留给调用方，
// 会留下「数字同源、角标各写一份」的半吊子状态（token 计量与「不适用」两条分支
// 最容易在搬运时丢条件）。
// 口径（R17）：不可用额度只作角标、不进合计；credits_na 渠道不参与合计；
// Token 计量渠道单列 tokens、**不并入**积分合计（与积分分开统计），但保留临期角标。
function channelSummaries(accounts) {
  const fmt = (n) => n.toLocaleString("zh-CN");
  const byCh = {};
  for (const a of accounts) {
    const g = a.group || "workbuddy";
    let c = byCh[g];
    if (!c) { c = byCh[g] = { n: 0, credits: 0, expiring: 0, unusable: 0, stale: 0, na: false, isToken: false, tokens: 0, term: "" }; }
    c.n++;
    if (!c.term) c.term = a.credits_term || "";
    if (a.credits_na) { c.na = true; continue; }
    // Token 计量渠道单列：只累加 token 数，**不并入**积分合计（与积分分开统计）。
    if (a.credits_unit === "token") { c.isToken = true; c.tokens += a.credits || 0; c.expiring += a.expiring_credits || 0; continue; }
    c.credits += a.credits || 0;
    c.expiring += a.expiring_credits || 0;
    c.unusable += a.unusable_credits || 0;
    if (a.credits_stale) c.stale++;
  }
  for (const c of Object.values(byCh)) {
    c.allStale = c.stale === c.n;
    if (c.na) {
      c.body = `<span class="credit-na">不适用</span>`;
    } else if (c.isToken) {
      // Token 计数：以 tokens 为单位单列，明示它不是积分。
      c.body = `<span class="cs-num">${fmtTokens(c.tokens)}</span>`
        + `<span class="cs-tok" title="本渠道额度以 token 计量，不计入「合计」">tokens</span>`
        + (c.expiring > 0 ? `<span class="cs-exp" title="${esc(expiringLabel(EXPIRING_DAYS))}，选号时优先消耗">临期${fmtTokens(c.expiring)}</span>` : "");
    } else if (c.allStale) {
      c.body = `<span class="credit-stale">待刷新</span>`;
    } else {
      c.body = `<span class="cs-num">${fmt(c.credits)}</span>`
        + (c.term ? `<span class="cs-term" title="本渠道的积分在站内叫「${esc(c.term)}」，仍计入积分合计">${esc(c.term)}</span>` : "")
        + (c.expiring > 0 ? `<span class="cs-exp" title="${esc(expiringLabel(EXPIRING_DAYS))}，选号时优先消耗">临期${fmt(c.expiring)}</span>` : "")
        + (c.unusable > 0 ? `<span class="cs-unu" title="账号名下、本工具不可消耗的额度（不计入合计）">不可用${fmt(c.unusable)}</span>` : "")
        + (c.stale > 0 ? `<span class="cs-stale" title="部分账号余额待刷新">${c.stale} 待刷新</span>` : "");
    }
  }
  return byCh;
}

// chSummariesOrder 渠道展示顺序（R142）：已知渠道按 CH_SUMMARY_ORDER，未登记的新渠道
// （自定义渠道等）按渠道名升序**垫后**（保证不丢行）。汇总条与列表视图的渠道块必须同序，
// 两处各排一次必然漂移，故收口到这里。
function chSummariesOrder(byCh) {
  return CH_SUMMARY_ORDER.filter((k) => byCh[k])
    .concat(Object.keys(byCh).filter((k) => !CH_SUMMARY_ORDER.includes(k)).sort());
}

// renderSummary 渠道积分汇总条：每渠道一行「可用总积分 / 临期」，末尾合计。
// 数据全部来自 state.accounts（pool 实时值），与账号卡片同源；
// 口径与 R17 一致：不可用额度只作角标、不进合计；credits_na（匿名）不参与合计。
function renderSummary() {
  const el = $("creditSummary");
  if (!el) return;
  if (!state.accounts.length) { el.classList.add("hidden"); return; }
  el.classList.remove("hidden");

  const byCh = channelSummaries(state.accounts);

  const fmt = (n) => n.toLocaleString("zh-CN");
  const chs0 = chSummariesOrder(byCh);
  // 「不适用」的虚拟渠道（oczen/kilo）默认不进汇总条：它们的 chip 只有一句「不适用」，
  // 既不反映余额也不参与合计，纯噪声。收起时改由末尾一枚开关 chip 汇总提示（点它原地展开），
  // 账号卡片同步收起。判据是「虚拟渠道」而不是「无积分」：cline/comate/自定义渠道虽然也
  // 无积分，但 chip 上的「N号」是用户亲手添加的账号，属于有效信息，不该默认消失
  // （否则用户粘完凭据只看得到一枚「不适用」开关，等于没刷出账号）。
  const naChs = chs0.filter((k) => isVirtualCh(k));
  const naAccts = naChs.reduce((n, k) => n + byCh[k].n, 0);
  let chs = showNoCredit ? chs0 : chs0.filter((k) => !isVirtualCh(k));
  // 用户手动隐藏的渠道：从汇总条移除，但在末尾保留“已隐藏 N 渠道”入口。
  const hiddenInSummary = chs.filter((k) => isChannelHidden(k));
  chs = chs.filter((k) => !isChannelHidden(k));

  let total = 0, totalExp = 0, staleChs = 0;
  let html = `<span class="cs-title">积分汇总</span>`;
  for (const k of chs) {
    const c = byCh[k];
    // R17 口径：口径过期的数字不当真值——全渠道待刷新时不进合计
    // （否则"待刷新"的旧值会悄悄抬高合计，用户看到的数字无从解释）。
    // Token 计量渠道不进积分合计（这就是「和积分分开统计」的落点）。
    if (!c.na && !c.isToken && !c.allStale) { total += c.credits; totalExp += c.expiring; }
    if (!c.na && !c.isToken && c.allStale) staleChs++;
    const body = c.body;
    const on = acctFilter === k ? " on" : "";
    html += `<span class="cs-chip clickable${on}" data-wg="${esc(k)}" role="button" tabindex="0"`
      + ` title="点击筛选该渠道账号，再次点击取消">${chBadge(k)}`
      + `<span class="cs-n">${c.n}号</span>${body}</span>`;
  }
  // 「全部」重置项：仅在有筛选时出现，点击清除筛选。整条不参与合计，故放在合计 chip 之前。
  if (acctFilter) {
    html += `<span class="cs-chip clickable cs-all" data-wg="" role="button" tabindex="0" title="显示全部账号">`
      + `<span class="cs-n">全部</span></span>`;
  }
  // 「不适用」开关：默认收起（只留这一枚），展开后上面会重新出现这些渠道的 chip。
  // 只覆盖虚拟渠道（oczen/kilo）：用户添加的无积分渠道（cline/comate/自定义）chip 常驻。
  // 入口刻意放在被隐藏 chip 的原位，不额外占工具栏一格（R103）。
  if (naChs.length) {
    const names = naChs.map(chLabel).join("、");
    const naTitle = showNoCredit
      ? `收起「不适用」渠道（${names}）及其账号卡片`
      : `展开「不适用」渠道（${names}）：这些是工具自带的匿名通道，无账号可添加，余额恒为「不适用」`;
    html += `<span class="cs-chip clickable cs-na${showNoCredit ? " on" : ""}" data-na-toggle="1"`
      + ` role="button" tabindex="0" title="${esc(naTitle)}">`
      + `<span class="cs-n">不适用</span><span class="cs-num">${naAccts}号</span>`
      + `<span class="cs-n">${showNoCredit ? "收起" : "展开"}</span></span>`;
  }
  if (hiddenInSummary.length) {
    html += `<span class="cs-chip clickable cs-hidden" data-hidden-toggle="1" role="button" tabindex="0"`
      + ` title="有 ${hiddenInSummary.length} 个渠道被隐藏，点击打开渠道显示设置">`
      + `<span class="cs-n">已隐藏</span><span class="cs-num">${hiddenInSummary.length}渠道</span></span>`;
  }
  html += `<span class="cs-chip cs-total" title="各渠道可用积分合计（不含「不可用」、匿名通道与 Token 计量渠道）">`
    + `<span class="cs-title">合计</span><span class="cs-num">${fmt(total)}</span>`
    + (totalExp > 0 ? `<span class="cs-exp">临期${fmt(totalExp)}</span>` : "")
    + (staleChs > 0 ? `<span class="cs-stale" title="有渠道整体待刷新，未计入合计">${staleChs} 渠道待刷新</span>` : "")
    + `</span>`;
  el.innerHTML = html;
}

// acctFilter 账号筛选状态：null = 全部；否则为渠道 key（provider.Kind）。
// 汇总条 chip 与账号卡片同源于 state.accounts，点某个渠道 chip 即筛选其账号卡片。
let acctFilter = null;

// acctView 账号页视图模式："card"（默认，两列卡片网格）| "list"（按渠道分组的单表）。
// 偏好只存本地（localStorage，与 usageDays / showNoCredit 同款「直读写 + 失败静默」），
// 不做服务端持久化；读到的值不是 "list"（被手改/旧值/空）一律回退**卡片**，不写盘也不报错。
const ACCT_VIEW_KEY = "acct-view";
let acctView = "card";
try { if (localStorage.getItem(ACCT_VIEW_KEY) === "list") acctView = "list"; } catch (e) { /* 存储不可用时保持默认卡片 */ }
function persistAcctView() {
  try { localStorage.setItem(ACCT_VIEW_KEY, acctView); } catch (e) { /* 忽略 */ }
}
// syncAcctViewSeg 同步功能按钮条上的视图切换高亮（高亮唯一真相 = acctView）。
function syncAcctViewSeg() {
  const seg = $("acctViewSeg");
  if (!seg) return;
  seg.querySelectorAll(".seg-btn").forEach((b) => {
    b.classList.toggle("active", b.dataset.view === acctView);
  });
}
// setAcctView 切换视图：落盘 + 高亮 + 重渲染账号区。
// 只重建账号容器内容（汇总条/费率角标与视图无关，不重算）；applyAcctFilter 紧随其后，
// 把「渠道筛选 + 不适用收起」的可见性落到新 DOM 上，否则刚切过去的列表会先全亮一帧。
function setAcctView(v) {
  acctView = v === "list" ? "list" : "card";
  persistAcctView();
  syncAcctViewSeg();
  renderAccounts();
  applyAcctFilter();
}

// showNoCredit 「不适用」账号（无积分概念的渠道：oczen/kilo/cline/自定义渠道）是否展开。
// **默认收起**：这些卡片永远只有一句「不适用」，却各占一整张卡片位置、汇总条上还各占一枚
// chip，页面上真正有余额的渠道反被稀释（2026-10-19 用户要求「不适用的默认隐藏掉，
// 但有时候又得看一下」）。开关放在汇总条末尾的「不适用 N号」chip 上——被隐藏的正是那几枚
// chip，展开入口就在原地，不额外占工具栏。选择持久化到 localStorage，刷新不弹回默认。
const SHOW_NA_KEY = "acct-show-na";
let showNoCredit = false;
try { showNoCredit = localStorage.getItem(SHOW_NA_KEY) === "1"; } catch (e) { /* 存储不可用时保持默认收起 */ }
function persistShowNoCredit() {
  try { localStorage.setItem(SHOW_NA_KEY, showNoCredit ? "1" : "0"); } catch (e) { /* 忽略 */ }
}

// hiddenChannels 用户手动隐藏的渠道 key 集合（账号管理页「渠道显示」功能）。
// 只影响账号区/汇总条展示，以及上方添加账号按钮/面板的可见性；不影响后端路由/签到/额度刷新。
// 持久化到 localStorage。
const HIDDEN_CH_KEY = "acct-hidden-channels";
const HIDE_ADD_PANEL_KEY = "acct-hide-add-panel";
let hiddenChannels = new Set();
let hideAddAccountPanel = false;
try {
  const raw = JSON.parse(localStorage.getItem(HIDDEN_CH_KEY) || "[]");
  if (Array.isArray(raw)) hiddenChannels = new Set(raw.filter((x) => typeof x === "string" && x));
} catch (e) { hiddenChannels = new Set(); }
try { hideAddAccountPanel = localStorage.getItem(HIDE_ADD_PANEL_KEY) === "1"; } catch (e) { hideAddAccountPanel = false; }
function persistHiddenChannels() {
  try { localStorage.setItem(HIDDEN_CH_KEY, JSON.stringify(Array.from(hiddenChannels))); } catch (e) { /* 忽略 */ }
}
function persistHideAddAccountPanel() {
  try { localStorage.setItem(HIDE_ADD_PANEL_KEY, hideAddAccountPanel ? "1" : "0"); } catch (e) { /* 忽略 */ }
}
function isChannelHidden(key) { return hiddenChannels.has(String(key || "")); }
function setChannelHidden(key, hidden) {
  key = String(key || "");
  if (!key) return;
  if (hidden) hiddenChannels.add(key); else hiddenChannels.delete(key);
  persistHiddenChannels();
  if (hidden && acctFilter === key) acctFilter = null;
  renderSummary();
  renderAccounts();
  applyAcctFilter();
  applyAddAccountVisibility();
}
function setHideAddAccountPanel(hidden) {
  hideAddAccountPanel = !!hidden;
  persistHideAddAccountPanel();
  applyAddAccountVisibility();
  renderHiddenChannelPicker();
}
function applyAddAccountVisibility() {
  const panel = $("addAccountPanel");
  if (panel) panel.classList.toggle("hidden", hideAddAccountPanel);
  // 单个添加按钮：按渠道隐藏（仅在面板显示时有意义；隐藏面板时整体已隐藏）
  document.querySelectorAll("[data-add-ch]").forEach((btn) => {
    const ch = btn.dataset.addCh || "";
    btn.classList.toggle("hidden", isChannelHidden(ch));
  });
  const btn = $("btnShowHiddenChannels");
  if (btn) btn.title = hideAddAccountPanel
    ? "管理渠道显示/隐藏（添加账号面板当前已隐藏）"
    : "管理账号页面渠道显示/隐藏";
}
function toggleHiddenChannelPicker() {
  const panel = $("hiddenChPanel");
  if (!panel) return;
  panel.classList.toggle("hidden");
  if (!panel.classList.contains("hidden")) renderHiddenChannelPicker();
}
function renderHiddenChannelPicker() {
  const panel = $("hiddenChPanel");
  if (!panel) return;
  const byCh = channelSummaries(state.accounts || []);
  const keys = chSummariesOrder(byCh);
  // 也包含当前已隐藏但可能暂无账号的渠道（避免隐藏后找不到入口恢复）
  for (const k of hiddenChannels) { if (!keys.includes(k)) keys.push(k); }
  // 补齐“添加账号”按钮对应的渠道（即使无账号也可配置是否显示添加按钮）
  document.querySelectorAll("[data-add-ch]").forEach((btn) => {
    const k = btn.dataset.addCh;
    if (k && !keys.includes(k)) keys.push(k);
  });
  const sorted = keys.slice().sort((a, b) => {
    const la = chLabel(a), lb = chLabel(b);
    return la < lb ? -1 : la > lb ? 1 : 0;
  });
  const panelToggle = `<div class="hidden-ch-section"><label class="hidden-ch-item hidden-ch-panel-toggle"><input type="checkbox" id="chkHideAddPanel" ${hideAddAccountPanel ? "checked" : ""}><span>隐藏整个“添加账号”面板</span></label><div class="hint">隐藏后上方所有渠道添加按钮不显示，可在此恢复。</div></div>`;
  if (!sorted.length) {
    panel.innerHTML = panelToggle + '<div class="hint">暂无可配置的渠道</div>';
    const chk = panel.querySelector("#chkHideAddPanel");
    if (chk) chk.addEventListener("change", () => setHideAddAccountPanel(chk.checked));
    return;
  }
  const items = sorted.map((k) => {
    const c = byCh[k];
    const n = c ? c.n : 0;
    const checked = isChannelHidden(k) ? "" : "checked";
    const label = `${chLabel(k)}${n ? ` (${n}号)` : ""}`;
    return `<label class="hidden-ch-item"><input type="checkbox" data-hch="${esc(k)}" ${checked}><span>${esc(label)}</span></label>`;
  }).join("");
  panel.innerHTML = panelToggle
    + `<div class="hidden-ch-section"><div class="hidden-ch-section-title">渠道显示（取消勾选=隐藏该渠道账号与添加按钮）</div><div class="hidden-ch-grid">${items}</div></div>`
    + `<div class="hidden-ch-actions"><button class="btn tiny" id="btnShowAllChannels">全部显示</button><button class="btn tiny" id="btnHideUnusedChannels">仅留有账号渠道</button></div>`;
  const chkPanel = panel.querySelector("#chkHideAddPanel");
  if (chkPanel) chkPanel.addEventListener("change", () => setHideAddAccountPanel(chkPanel.checked));
  panel.querySelectorAll("input[data-hch]").forEach((inp) => {
    inp.addEventListener("change", () => setChannelHidden(inp.dataset.hch, !inp.checked));
  });
  const showAll = panel.querySelector("#btnShowAllChannels");
  if (showAll) showAll.onclick = () => { hiddenChannels.clear(); persistHiddenChannels(); acctFilter = null; renderSummary(); renderAccounts(); applyAcctFilter(); applyAddAccountVisibility(); renderHiddenChannelPicker(); };
  const hideUnused = panel.querySelector("#btnHideUnusedChannels");
  if (hideUnused) hideUnused.onclick = () => {
    const by = channelSummaries(state.accounts || []);
    hiddenChannels = new Set(chSummariesOrder(by).filter((k) => !by[k] || by[k].n === 0));
    persistHiddenChannels(); if (acctFilter && isChannelHidden(acctFilter)) acctFilter = null;
    renderSummary(); renderAccounts(); applyAcctFilter(); applyAddAccountVisibility(); renderHiddenChannelPicker();
  };
}

// isNoCreditAcct 该账号是否「无积分概念」：以后端下发的 credits_na 为准（与汇总条同口径，
// 含 R66 的自定义渠道动态判定），不在前端另维护一份渠道名单。
// ⚠️ 它只决定「积分区显示不适用 + 隐藏刷新积分入口」，**不决定**是否默认收起（见 isVirtualAcct）。
const isNoCreditAcct = (a) => Boolean(a && a.credits_na);

// toggleNoCredit 展开/收起「不适用」渠道与账号卡片。
function toggleNoCredit() {
  showNoCredit = !showNoCredit;
  persistShowNoCredit();
  // 收起时若正筛选着某个被收起的虚拟渠道，必须先清筛选：否则筛选态指向已隐藏的渠道，
  // 网格一片空白，而用来取消筛选的「全部」chip 也随汇总条一起消失了。
  if (!showNoCredit && acctFilter
      && (state.accounts || []).some((a) => isVirtualAcct(a) && (a.group || "workbuddy") === acctFilter)) {
    acctFilter = null;
  }
  // 重渲染账号卡片而不只改 class：hidden 的直接来源是 renderAccounts 里的 naHiddenClass，
  // 只靠 applyAcctFilter 改 class 时，任何一次 render() 都会把收起态“覆盖回去”（两处各写一份
  // 可见性就是漂移源）。重渲染卡片的代价很小，换来单一真相。
  renderSummary();
  renderAccounts();
  applyAcctFilter();
}

// applyAcctFilter 按 acctFilter 显示/隐藏**账号单元**（卡片与列表行共用同一处判据），
// 并顺手把过滤后一行不剩的分组容器整体隐藏（列表视图）。
// ACCT_UNIT_SEL 是两种视图「账号单元」的唯一选择器：可见性只在这一处落地，
// 新增视图形态只需改这个常量，不得各视图各写一份可见性（票 02 的锚点要求）。
const ACCT_UNIT_SEL = ".acct-card, .acct-row";
// 逐条读 data-group（由渲染函数写入的**渠道 key**，不是 CSS 短类名）：
//   自定义渠道的短类名一律是 custom，拿类名反查会把它们全归到同一个 key 上，
//   而“点某渠道 chip 只留该渠道”本来就不能靠类名区分（R99）。
function applyAcctFilter() {
  const grid = $("acctList");
  if (!grid) return;
  let shown = 0;
  grid.querySelectorAll(ACCT_UNIT_SEL).forEach((card) => {
    // 变量名沿用 card：列表行与卡片是同一个「账号单元」，两种视图共用这条判据。
    const key = card.dataset.group || "";
    // 三道独立过滤，取「与」：① 渠道 chip 筛选；② 收起「不适用」账号；③ 用户手动隐藏渠道。
    // 必须同时判——筛选到某渠道时也不该把它被收起的「不适用」账号漏出来。
    const naHidden = !showNoCredit && card.dataset.na === "1";
    const userHidden = isChannelHidden(key);
    const show = !naHidden && !userHidden && (!acctFilter || key === acctFilter);
    card.classList.toggle("hidden", !show);
    if (show) shown++;
  });
  // 列表视图的分组容器：一行不留就整体隐藏（空分组没有任何信息量）。
  // 判据**派生自**账号单元的最终可见性（不重算筛选条件），单一真相仍是上面那两行；
  // 不得用 :has() —— 静态检查器无法覆盖隐式选择器，且它会把判据藏进 CSS。
  grid.querySelectorAll(".acct-group").forEach((grp) => {
    const anyVisible = Array.from(grp.querySelectorAll(ACCT_UNIT_SEL))
      .some((u) => !u.classList.contains("hidden"));
    grp.classList.toggle("hidden", !anyVisible);
  });
  // 全部卡片都被收起时给出可执行的提示：留一片空白会被当成「账号丢了」。
  const tip = $("acctHiddenTip");
  if (tip) {
    const total = grid.querySelectorAll(ACCT_UNIT_SEL).length;
    const naTotal = grid.querySelectorAll('.acct-card[data-na="1"], .acct-row[data-na="1"]').length;
    const userHiddenTotal = Array.from(grid.querySelectorAll(ACCT_UNIT_SEL)).filter((u) => isChannelHidden(u.dataset.group || "")).length;
    const hideByNa = total > 0 && shown === 0 && naTotal > 0 && userHiddenTotal === 0;
    const hideByUser = total > 0 && shown === 0 && userHiddenTotal > 0;
    const hide = hideByNa || hideByUser;
    tip.classList.toggle("hidden", !hide);
    if (hideByUser) {
      tip.textContent = `已隐藏 ${hiddenChannels.size} 个渠道的账号 · 点击上方 ⛭「渠道显示」恢复`;
    } else if (hideByNa) {
      tip.textContent = `已收起 ${naTotal} 个虚拟账号（oczen/kilo 匿名通道）· 点汇总条末尾的「不适用」展开`;
    }
  }
}

// setAcctFilter 设置筛选并同步汇总条高亮与账号卡片可见性。
function setAcctFilter(kind) {
  acctFilter = (acctFilter === kind) ? null : kind; // 再次点击同一渠道 = 取消
  renderSummary();
  applyAcctFilter();
}

// bindSummaryFilter 汇总条 chip 点击/键盘筛选（事件委托，绑定一次）。
function bindSummaryFilter() {
  const el = $("creditSummary");
  if (!el) return;
  const pick = (target) => {
    // 「不适用」开关走独立分支：它不是渠道筛选（没有 data-wg），点了要展开/收起整组。
    if (target.closest("[data-na-toggle]")) { toggleNoCredit(); return; }
    const chip = target.closest(".cs-chip.clickable");
    if (!chip) return;
    // 新增：若点到已隐藏渠道 chip，打开设置面板
    if (chip.classList.contains("cs-hidden")) { toggleHiddenChannelPicker(); return; }
    setAcctFilter(chip.dataset.wg || null);
  };
  el.addEventListener("click", (e) => pick(e.target));
  el.addEventListener("keydown", (e) => {
    if (e.key === "Enter" || e.key === " ") { e.preventDefault(); pick(e.target); }
  });
}
// bindHiddenChannelButtons 渠道显示/隐藏功能专用绑定（在页面加载后、DOM 就绪时一次绑定）。
function bindHiddenChannelButtons() {
  const btn = $("btnShowHiddenChannels");
  if (!btn) return;
  btn.addEventListener("click", (e) => {
    e.stopPropagation(); // 防止冲击 creditSummary 的 click 事件
    toggleHiddenChannelPicker();
  });
  // 关闭面板时点击页面其他区域收起
  document.addEventListener("click", (e) => {
    const panel = $("hiddenChPanel");
    const trigger = $("btnShowHiddenChannels");
    if (!panel || !trigger) return;
    const isClickInside = panel.contains(e.target) || trigger.contains(e.target);
    if (!isClickInside) { panel.classList.add("hidden"); }
  });
}

// checkinPending 后端如实的「上游尚未发放」形态（CheckinNoCampaign）：调度器已跑过领取，
// 只是上游这天没有可领的东西（ModelScope：「上游还没有发放」）。它不是失败（R150）——
// 卡片必须显示中性文案，绝不能报红「签到失败」。
const CHECKIN_PENDING_RE = /上游还没有发放|无可用签到活动|无领取活动/;
// checkinStatusTag 有签到活动渠道的签到状态徽标：
//   成功 → 显示后端如实文案（含金额，如「领到 200 魔粒」），缺失时退回「签到成功」；
//   待发放 → 中性文案（title 带完整原因）；其余失败 → 红标（原因放 title）。
function checkinStatusTag(a) {
  const msg = String(a.last_checkin_msg || "").trim();
  if (a.last_checkin_ok) {
    const ok = msg && msg !== "ok" ? msg : "签到成功";
    return `<span class="tag ok" title="${esc(msg || "签到成功")}">${esc(ok)}</span>`;
  }
  if (CHECKIN_PENDING_RE.test(msg)) {
    return `<span class="tag neutral" title="${esc(msg)}">${esc(msg)}</span>`;
  }
  return `<span class="tag bad" title="${esc(msg || "签到失败")}">签到失败</span>`;
}

// acctParts 单个账号在**两种视图下共用**的展示片段（昵称 / 状态徽标 / 操作按钮）。
// 卡片与列表行都必须消费它：两处各推导一遍状态徽标，必然出现「停用原因只挂在卡片上、
// 列表里悄悄丢了」这类漂移；同时卡片模板的输出也因此逐字未变（票 02 的锚点要求）。
function acctParts(a) {
    const noCheckin = noExplicitCheckin(a.group); // 无显式签到，签到按钮灰掉
    const noCheckinTitle = a.group === "workbuddyai"
      ? "无需手动签到：定时自动对话保活并领取日活奖励"
      : `${chLabel(a.group)} 不支持手动签到`;

    // 签到状态徽标。判断顺序：**先判「本渠道无签到」再判时间戳**（issue #210）。
    // 反过来（旧实现）会让灰分支永不可达——无签到渠道被巡检写过一次时间戳后，
    // 面板上就永远是红色「签到失败」，即使积分照常到账。
    // 判据只看 noCheckin（不再叠加 !last_checkin_ok）：旧版本写下的 ok=true 也不该
    // 让一个根本没有签到活动的渠道显示绿色「签到成功」。
    const checkinTag = noCheckin
      ? `<span class="tag neutral" title="${esc(noCheckinTitle)}">${noCheckinText(a.group)}</span>`
      : a.checkin_disabled
        ? '<span class="tag neutral" title="该账号已暂停签到，恢复后照常定时签到">已暂停签到</span>'
        : a.last_checkin_at
          ? checkinStatusTag(a)
          : '<span class="tag neutral">未签到</span>';

    // 账号级签到暂停：只停该账号的签到，不影响对话与余额刷新。
    // 刻意放在签到状态标签旁、用文字——顶部操作行的 ⏸ 是「停用整个账号」，
    // 放那里会误读。无签到活动的渠道不显示。
    // 小浣熊新手任务入口（首次电脑端/手机端登录奖励，各 3000 分）：
    // 仅 raccoon 渠道显示；其余渠道无此概念。
    const onboardingBtn = a.group === "raccoon"
      ? `<button class="checkin-toggle" title="查看/领取新手任务（首次电脑端与手机端登录奖励，各 3000 分）" onclick="openRaccoonOnboarding('${a.uid}')">新手任务</button>`
      : "";
    const pauseBtn = noCheckin ? "" : a.checkin_disabled
      ? `<button class="checkin-toggle on" title="恢复该账号的定时与手动签到" onclick="toggleCheckinPaused('${a.uid}', false)">恢复签到</button>`
      : `<button class="checkin-toggle" title="暂停该账号的定时与手动签到（不影响对话与余额刷新）" onclick="toggleCheckinPaused('${a.uid}', true)">暂停签到</button>`;

    const disableIcon = a.disabled ? "▶" : "⏸";
    const disableTitle = a.disabled ? "启用" : "停用";
    // 停用原因徽标（R135）：账号被「自动停用」时（典型：这个 WPS 账号在 Comate 侧
    // 一个模型都没有），卡片原本只有灰底 + ▶，用户既不知道为什么被停，也不知道
    // 点 ▶ 有没有用。后端 pool.Status 已带 reason（手工停用是「手动停用」）。
    const disabledReason = String(a.reason || "");
    const disabledTag = (a.disabled && disabledReason)
      ? `<span class="tag neutral" title="${esc(disabledReason)}">已停用 · ${esc(disabledReason.length > 16 ? disabledReason.slice(0, 16) + "…" : disabledReason)}</span>`
      : "";

    // 冷却标签（后端 pool.Status 已透出 cooling/until/reason，此前前端未渲染）。
    // 为什么需要：账号被冷却时挑号会跳过它，表现为「积分明明很多却报 503/上游限流」,
    // 而卡片上毫无提示——用户只能靠猜。这里把「冷却到几点 + 原因」直接摆出来。
    // until 由后端 fmtTime 预格式化为 "01-02 15:04"（24h 制），为空则退化为「冷却中」。
    // 24h 制歧义修复（如 10-18 07:07 是次日清晨，却极易被读成「19 点显示成 7 点」）：
    // 后端同时透出 until_ts，这里实时算出「剩 X 时 X 分」并列展示，绝对时刻 +
    // 相对时长双保险，跨零点不再误读；无 until_ts（旧后端）时退回纯文案，不破兼容。
    const coolingTag = a.cooling
      ? `<span class="tag warn" title="${esc(a.reason || "冷却中")}">冷却至 ${esc(a.until || "-")}${a.until_ts ? `<span data-until-ts="${a.until_ts}">（${fmtLeft(a.until_ts)}）</span>` : ""}</span>`
      : "";
    const checkinBtn = noCheckin || a.checkin_disabled
      ? `<span class="icon-op off" title="${a.checkin_disabled ? "已暂停签到" : esc(noCheckinTitle)}" onclick="return false">✓</span>`
      : `<span class="icon-op" title="签到" onclick="checkin('${a.uid}')">✓</span>`;

    // 无积分账号分三类，处理不同：
    // - oczen/kilo（虚拟账号）：根本没有账号概念，只保留「不可操作」的静态指示，
    //   不给刷新积分/停用/删除入口——后端也会硬拒，避免用户白点一次。
    // - cline/comate（真实账号但查不到积分）：账号可停用/删除/改名，只去掉
    //   签到/刷新积分两个无意义按钮（comate 一份 wps_sid = 一个 WPS 账号，粘错就得能删）。
    // - 自定义渠道（R66）：无积分/无签到，但账号可在设置里停用/删除，同上。
    // 判定优先用后端下发的 credits_na（单一真相），前端名单只作旧载荷的兜底。
    const noCredits = isNoCreditAcct(a) || hasNoCredits(a.group);
    // 「固定账号」只对**没有账号概念**的虚拟条目成立：
    // 旧实现用 `noCredits && !isCustomGroup(...)`，把 cline/comate 这类「有真实账号但查不到积分」
    // 的渠道也当成固定账号 ⇒ 卡片只剩 🔒，无法删除/停用/改名，而 comate 是真多账号池
    // （后端 RemoveAccount/DisableAccount 只硬拒 Oczen/Kilo）⇒ 粘错 sid 就永久卡住（2026-10-28 修正）。
    const fixedAcct = VIRTUAL_ACCOUNTS.has(a.group);
    // 问号图标：hover 展示 oczen 通道说明（免费反代范围/私有 Key/代理三项）。
    // 放在锁头左侧；用独立的 help 样式（正常亮度 + help 光标），不可点击但 tooltip 可用。
    // title 内换行用 &#10;（HTML 属性实体），字面 \n 会被部分浏览器吞掉导致无 tooltip。
    const oczenHelp = `<span class="icon-op help" title="关于 OpenCodeZen 通道：&#10;1. 本工具仅反代其免费模型（绕过官方客户端限制）；付费账号可直接使用官方端点，无需经此通道&#10;2. 在 OpenCodeZen 获取的 API-Key 可在设置中配置，避免匿名账号共享限额超限&#10;3. 地域受限的免费模型（如 muse-spark 系）会经「备用上游通道」自动重发（设置里配置代理地址；未配置则原文透传 403）">?</span>`;
    // kilo 的说明与 oczen 不同：没有私有 Key 可配，也没有备用通道重放。
    const kiloHelp = `<span class="icon-op help" title="关于 Kilo 免费池：&#10;1. 上游是 api.kilo.ai 网关的免费模型池，**不需要任何凭据**（无账号、无 Key）&#10;2. 只反代免费池（模型清单里 isFree=true 的那些）；请求付费模型会返回 PAID_MODEL_AUTH_REQUIRED&#10;3. 无签到、无积分，故没有「刷新积分」入口">?</span>`;
    const channelHelp = a.group === "kilo" ? kiloHelp : oczenHelp;
    // 登录态失效（401/登录已失效）：徽标 + 一键重新登录（#134）。
    const sessionDeadTag = a.session_dead
      ? `<span class="tag bad" title="${esc(a.session_dead_reason || "登录态已失效，请重新登录")}">需重新登录</span>`
      : "";
    // 凭据缺 refresh_token（目前只有 OfficeAce，见后端 refreshTokenMissing）：
    // 性质与「登录态失效」不同 —— 不是被上游拒了，而是本地根本没这条凭据，
    // **不会自愈**，所以徽标要**持久**显示（原先只在导入那一刻弹一次提示，事后无从复查）。
    // 用 warn 色与 bad 区分：前者「还能对话，但积分/签到不可用」，后者「登录已失效」。
    const missingRT = Boolean(a.refresh_token_missing);
    const missingRTTag = missingRT
      ? `<span class="tag warn" title="${esc(a.refresh_token_missing_reason || "凭据缺 refresh_token：积分/签到不可用，需重新登录或重新导入")}">缺续期凭据</span>`
      : "";
    const needRelogin = Boolean(a.session_dead) || missingRT;
    // lingxi 特例文案：重登弹的是双路径弹层（浏览器登录 / 粘贴 wps_sid 任选），
    // 且 wps_sid 不回传身份字段——重登会落成新条目，旧失效卡需手动删。
    const reloginTitle = isModelScopeCh(a.group)
      ? "重新粘贴 Access Token（两区 token 不通用；同一枚 token 重贴不会新增账号，可直接覆盖失效凭据）"
      : a.group === "lingxi"
      ? "重新登录（浏览器登录或重新粘贴 wps_sid 均可；重登会落成新条目，旧失效卡片请手动删除）"
      : missingRT
      ? "重新登录（本账号缺 refresh_token，积分/签到不可用；登录成功后自动补签）"
      : "重新登录（跳转登录页换新凭据，成功后自动补签）";
    // 一键重新登录：沿用既有内联 onclick 形态（本仓无 CSP 头，全文件已有 10 处同款写法）。
    // 渠道差异由 `startLogin` 内部**分派**：OfficeAce 是「华为云授权码 + 云端轮询捕获」的
    // 两步流程，必须走 startOfficeAceWebLogin（→ POST /api/login/officeace_auto），不能走
    // 一次性的 POST /api/login/start。2026-10-18 修正：先前 OfficeAce 的 ⟳ 直接打
    // /api/login/start，而后端 StartLoginFor 未登记 officeace ⇒ 点了只弹
    // `unknown login provider officeace`（死按钮，独立复核抓出）。
    // Lingxi 是完整登录流（login_lingxi CDP）：⟳ 统一走 startLogin、
    // 进 RELOGIN_CHANNELS，登录弹窗里主按钮「浏览器登录」+ 次按钮「粘贴 wps_sid」。
    const reloginAction = `startLogin('${a.group}')`;
    const reloginBtn = needRelogin && RELOGIN_CHANNELS.has(a.group)
      ? `<span class="icon-op" title="${reloginTitle}" onclick="${reloginAction}">⟳</span>`
      : "";
    const ops = fixedAcct
      ? `${channelHelp}<span class="icon-op off" title="固定账号，不可停用/删除" onclick="return false">🔒</span>`
      : `${checkinBtn}
          ${reloginBtn}
          ${noCredits ? "" : `<span class="icon-op" title="刷新积分" onclick="refreshOne('${a.uid}')">↻</span>`}
          <span class="icon-op warn" title="${disableTitle}" onclick="toggleDisable('${a.uid}',${a.disabled})">${disableIcon}</span>
          <span class="icon-op danger" title="${isCustomGroup(a.group) ? esc("删除账号（自定义渠道将移除整个渠道配置）") : "删除账号"}" onclick="removeAcct('${a.uid}')">✕</span>`;
    // 显示名：点击直接弹出改名框（匿名渠道不可改，降级为普通文本）。
    // oczen 特例：渠道名已由 badge 承担，名字按凭证形态显示「匿名/私有Key」。
    const isOczen = a.group === "oczen";
    const oczenName = (state.oczen_api_key || "") ? "私有Key" : "匿名";
    const nameHtml = fixedAcct
      ? `<span class="acct-name">${esc(isOczen ? oczenName : (a.nickname || shortUid(a.uid)))}</span>`
      : `<span class="acct-name editable" title="点击修改显示名" onclick="openRename('${a.uid}','${esc(a.nickname || shortUid(a.uid)).replace(/'/g, "&#39;")}')">${esc(a.nickname || shortUid(a.uid))}</span>`;

    // 停用 / 冷却 / 默认收起在两种视图下换的是「行的样式类」，故 acctParts 只交出**事实**，
    // 类名由各视图自取（卡片 .disabled/.cooling，列表行 .disabled-row/.cooling-row）。
    return {
      noCredits,
      fixedAcct,
      nameHtml,
      ops,
      disabled: Boolean(a.disabled),
      cooling: Boolean(a.cooling),
      // 默认收起的「不适用」账号：渲染时就带 hidden（而不是等 applyAcctFilter），
      // 首帧不会先闪一排「不适用」再消失；applyAcctFilter 后续负责保持同步。
      naHidden: !showNoCredit && isVirtualAcct(a),
      tags: `${coolingTag}${disabledTag}${sessionDeadTag}${missingRTTag}${checkinTag}${pauseBtn}${onboardingBtn}`,
    };
}

// acctCardHtml 卡片模式下单个账号的卡片。
// ⚠️ 输出**逐字保持升级前形态**：既有断言按 `class="acct-card…" data-group=` 切分取卡，
//    字段顺序/空白一变就是几十条断言同时变红（票 02 明确要求卡片分支零改动）。
function acctCardHtml(a) {
  const p = acctParts(a);
  const { noCredits, nameHtml, ops } = p;
  const disabledClass = p.disabled ? " disabled" : "";
  const coolingClass = p.cooling ? " cooling" : "";
  const naHiddenClass = p.naHidden ? " hidden" : "";
  return `
    <div class="acct-card${disabledClass}${coolingClass}${naHiddenClass}" data-group="${esc(a.group || "workbuddy")}" data-na="${isVirtualAcct(a) ? 1 : 0}">
      <div class="acct-top">
        <div>
          ${chBadge(a.group)}
          ${nameHtml}
        </div>
        <div class="acct-ops">
          ${ops}
        </div>
      </div>
      <div class="acct-uid">UID: ${esc(shortUid(a.uid))}</div>
      <div class="acct-mid">
        <div class="acct-credits${noCredits ? "" : " clickable"}" data-uid="${a.uid}"${noCredits ? "" : ` onclick="showCreditDetail(event,'${a.uid}')" title="点击查看积分明细（含分页）" role="button" tabindex="0" onkeydown="if(event.key==='Enter'||event.key===' '){event.preventDefault();showCreditDetail(event,'${a.uid}')}"`}>${creditsText(a)}</div>
        <div class="acct-checkin">${p.tags}</div>
      </div>
    </div>`;
}

// acctRowHtml 列表模式下单个账号的行（五列：平台 / 账号 / 积分 / 状态 / 操作）。
// 行本身**不可点**（行内已有停用/删除等破坏性动作），只有积分单元格与昵称各自可点；
// 状态徽标与操作按钮全部来自 acctParts —— 卡片上有的这里必须有，不另立一套。
// 平台格**只有渠道徽标一个元素**（徽标自带渠道名，不再重复显示名；徽章/配色单一来源 R99）；
// 昵称 + `UID: <短 uid>` 归账号格（UID 跟着账号走，不挪进平台格）。
// 积分格刻意沿用卡片的语义类 acct-credits（+ 表格列类 cell-credits）：
//   明细浮窗的「点另一个账号=切换不关」与「就地回写积分格」都认 acct-credits，
//   列表里少这个类会让那两条链路静默失灵（spec 已知风险 ④：刻意复用卡片语义类名）。
function acctRowHtml(a) {
  const p = acctParts(a);
  const cls = "acct-row"
    + (p.disabled ? " disabled-row" : "")
    + (p.cooling ? " cooling-row" : "")
    + (p.naHidden ? " hidden" : "");
  return `
      <tr class="${cls}" data-group="${esc(a.group || "workbuddy")}" data-na="${isVirtualAcct(a) ? 1 : 0}">
        <td class="cell-platform">${chBadge(a.group)}</td>
        <td class="cell-acct">${p.nameHtml}<div class="cell-uid">UID: ${esc(shortUid(a.uid))}</div></td>
        <td class="num cell-credits acct-credits${p.noCredits ? "" : " clickable"}" data-uid="${a.uid}"${p.noCredits ? "" : ` onclick="showCreditDetail(event,'${a.uid}')" title="点击查看积分明细（含分页）" role="button" tabindex="0" onkeydown="if(event.key==='Enter'||event.key===' '){event.preventDefault();showCreditDetail(event,'${a.uid}')}"`}>${creditsTextRow(a)}</td>
        <td class="cell-tags">${p.tags}</td>
        <td class="cell-ops">${p.ops}</td>
      </tr>`;
}

// acctGroupsHtml 列表视图的整表（**单表**）：唯一一处列名表头（thead），表体按渠道分段
// ——每段一个 tbody（分组容器），容器内**只有账号行**。
//   · 分组行（渠道标题 /「N 号」/ 该渠道小计）已于 2026-11-16 整体删除（R157 修订）：
//     渠道合计只住上方汇总条，表格里一行渠道级数字都没有；
//   · 分组键从 channelSummaries 派生（没有账号就没有键 ⇒ 空渠道不出现），
//     但**不消费它的任何数字**（c.body / c.credits / c.tokens 一个都不用）——
//     表格里再算一份小计必然与汇总条漂移，这是硬性反向护栏；
//   · 分组顺序沿用 chSummariesOrder（R142：内建按显示名字节序、自定义垫底），
//     分组内保持后端下发原序（不排序）。
function acctGroupsHtml() {
  const byCh = channelSummaries(state.accounts);
  const groups = chSummariesOrder(byCh).map((k) => {
    if (!byCh[k]) return "";
    const rows = state.accounts
      .filter((a) => (a.group || "workbuddy") === k)
      .map(acctRowHtml).join("");
    return `<tbody class="acct-group" data-group="${esc(k)}">${rows}</tbody>`;
  }).join("");
  return `<div class="tbl-scroll"><table class="acct-table" id="acctTable">`
    + `<thead><tr><th class="col-platform">平台</th><th class="col-acct">账号</th>`
    + `<th class="num col-credits">积分</th><th class="col-status">状态</th><th class="col-ops">操作</th></tr></thead>`
    + groups + `</table></div>`;
}

// renderAccounts 账号区渲染：卡片网格 / 列表两视图**互斥**（容器类名与内容一起切），
// 使「卡片模式无表格 / 列表模式单表」在结构上不可能同时成立。
function renderAccounts() {
  const grid = $("acctList");
  const empty = $("acctEmpty");
  if (!state.accounts.length) {
    grid.innerHTML = "";
    grid.classList.remove("list-mode");
    empty.classList.remove("hidden");
    return;
  }
  empty.classList.add("hidden");

  const listMode = acctView === "list";
  grid.classList.toggle("list-mode", listMode);
  grid.innerHTML = listMode ? acctGroupsHtml() : state.accounts.map(acctCardHtml).join("");
  applyAddAccountVisibility();
}

function renderTimes() {
  const box = $("timesBox");
  box.innerHTML = (state.checkin_times || []).map((t) =>
    `<span class="time-chip" title="点击删除" onclick="delTime('${t}')">${t} ✕</span>`).join("");
  $("nextCheckin").textContent = state.next_checkin || "-";
}

// channelCredits 汇总某渠道全部账号的可用额度（与积分汇总条同源 state.accounts）。
//
// 返回 { bal, unit }：unit 为 ""（积分）或 "token"（Token 计数，如 ZCode）。
// ⚠️ 调用方**必须**按 unit 选单位与格式化（token 用 fmtTokens、积分用 fmtNum）——
// 否则会把上亿 token 显示成「N 分」（2026-10-17 用户截图报告：费率页 ZCode 角标
// 显示「余额 8,000,000 分」，正是漏了这一步）。
// 无该渠道账号时返回 null（不渲染角标，避免显示误导性的 0）。
function channelCredits(kind) {
  if (!state || !state.accounts) return null;
  let sum = 0, has = false, unit = "";
  for (const a of state.accounts) {
    if ((a.group || "workbuddy") !== kind) continue;
    if (a.credits_na) return null; // 匿名渠道无额度概念
    has = true;
    if (a.credits_unit === "token") unit = "token";
    sum += a.credits || 0;
  }
  return has ? { bal: sum, unit } : null;
}

// tabBalText 渠道 tab 余额角标文案（按计量单位切换：token 与积分分开显示）。
function tabBalText(v) {
  if (!v) return "";
  return v.unit === "token"
    ? `余额 ${fmtTokens(v.bal)} tokens`
    : `余额 ${fmtNum(v.bal)} 分`;
}

// tabBalTitle 角标 tooltip：明示单位与统计口径（token 不计入积分合计）。
function tabBalTitle(v) {
  return v && v.unit === "token"
    ? "该渠道全部账号当前可用 Token 数（与积分分开统计，不计入积分合计）"
    : "该渠道全部账号当前可用积分合计";
}

// fmtNum 千分位整数（与汇总条的 fmt 同口径，独立命名避免作用域冲突）。
function fmtNum(n) {
  return n.toLocaleString("zh-CN");
}

// refreshTabBalances 就地更新费率渠道 tab 的积分余额角标。
// 账号余额刷新远频于费率表（state 每次 loadState 都更新，fees 只在加载/手动刷新时变），
// 若只在 renderFees 里写余额，账号刷新后角标会停在旧值。这里在每次 render() 时
// 只改角标文本（不重建 DOM），既保持最新又不打断用户浏览/滚动。
function refreshTabBalances() {
  const box = $("feesBox");
  if (!box) return;
  box.querySelectorAll(".fees-tab[data-feech]").forEach((tab) => {
    const bal = channelCredits(tab.dataset.feech);
    const el = tab.querySelector(".fees-tab-bal");
    if (bal === null) {
      if (el) el.remove();
      return;
    }
    const txt = tabBalText(bal);
    const tip = tabBalTitle(bal);
    if (el) {
      if (el.textContent !== txt) el.textContent = txt;
      if (el.title !== tip) el.title = tip;
    }
    else { const s = document.createElement("span"); s.className = "fees-tab-bal"; s.textContent = txt; s.title = tip; tab.appendChild(s); }
  });
}

// feeChannelAccessHtml 费率页里「自定义渠道」的接入点一行（R119）：
// 面板被当成「模型接入点总表」用，需要一眼看到每个渠道走哪条线、用哪把 key。
// 内建渠道没有 base_url/api_key（endpoint 在代码里写死）⇒ 返回空串，不占位。
// key 只显示脱敏值：明文绝不随费率接口批量下发，只在用户点「复制」那一刻按需取（见 copyCustomKey）。
function feeChannelAccessHtml(ch) {
  if (!ch || !ch.base_url) return "";
  const key = ch.api_key_masked || "（未配置 key）";
  return `<div class="fee-access">
    <span class="fee-access-k">接入点</span><code class="fee-access-v fee-copy-url" role="button" tabindex="0"
      data-copy="${esc(ch.base_url)}" title="点击复制接入点：${esc(ch.base_url)}">${esc(ch.base_url)}</code>
    <span class="fee-access-k">api-key</span><code class="fee-access-v fee-copy-key" role="button" tabindex="0"
      data-ch="${esc(ch.channel)}" title="点击复制完整 api-key（此时才向后端取明文，不批量下发）">${esc(key)}</code>
    <!-- R122：「显示全部模型」开关——默认关（只列已添加的），打开则**立即**拉一次该渠道 /models，
         把上游全部模型（含能力）列在旁边，不写进配置。包在 span 里而不是写进 .switch：
         .switch 本身是 42x24 的定位盒子，把文字塞进去会被clip 掉 -->
    <span class="fee-all-wrap" title="打开后立即拉取该接入点的 /models，列出全部可添加模型与能力（只展示，不写入配置）">
      <label class="switch"><input type="checkbox" data-allmodels="${esc(ch.channel)}"${feeShowAll.has(ch.channel) ? " checked" : ""}><span class="slider"></span></label>
      <span class="fee-access-k">显示全部模型</span>
    </span>
  </div>`;
}

// feeShowAll / feeAllData：费率页「显示全部模型」的开关状态与拉取结果。
// renderFees 每 30s 随 loadFees 重渲染，这两个集合必须活在模块级，否则开关一刷新就丢。
const feeShowAll = new Set();
const feeAllData = {};

// feeAllBoxHtml 渲染拉取结果：已添加的标「已添加」，未添加的标「未添加」（只展示，
// 真要添加回自定义渠道面板点「＋ 模型」）。能力沿用 capSummaryHtml，不编造默认值。
function feeAllBoxHtml(chName) {
  const d = feeAllData[chName];
  if (!d) return `<div class="fee-all-box"><span class="hint">（正在拉取…）</span></div>`;
  if (d.err) return `<div class="fee-all-box"><span class="hint" style="color:var(--danger)">${esc(d.err)}</span></div>`;
  const rows = d.rows.map((r) => `<span class="fee-all-item${r.added ? " added" : ""}" title="${r.added ? "已添加，可直接使用" : "尚未添加：回「自定义模型」面板点「＋ 模型」加入"}">` +
    `<code>${esc(r.id)}</code>${capSummaryHtml(r.cap)}${r.added ? "" : "<span class=\"cm-meta cap-unknown\">未添加</span>"}</span>`).join("");
  return `<div class="fee-all-box"><div class="hint">共 ${d.rows.length} 个（点接入点行的开关可收起）</div>${rows}</div>`;
}

// toggleFeeAllModels 开关切换：打开时**才**发探测请求（费率页每 30s 轮询，不得把它变常开）。
// api_key 传脱敏串，后端按渠道名换成真值（与「列表永不收明文」同一口径）。
async function toggleFeeAllModels(chName, on) {
  if (!on) { delete feeAllData[chName]; feeShowAll.delete(chName); rerenderFees(); return; }
  feeShowAll.add(chName);
  const ch = (renderFees.last || {}).channels ? renderFees.last.channels.find((c) => c.channel === chName) : null;
  rerenderFees();
  if (!ch || !ch.base_url) { feeAllData[chName] = { err: "该渠道没有可探测的接入点" }; return void rerenderFees(); }
  try {
    const res = await api("/api/config/custom_channel_test", { name: chName, base_url: ch.base_url, api_key: ch.api_key_masked || "" });
    if (!res || !res.ok) {
      const tried = ((res && res.tries) || []).map((t) => `${t.url} → ${t.status || t.err || "?"}`).join("； ");
      feeAllData[chName] = { err: `拉取失败：${(res && res.error) || "上游未返回模型列表"}${tried ? `（试过：${tried}）` : ""}` };
    } else {
      // 费率行的 ID 带渠道前缀（`ch/model`，R52），而上游 /models 回的是裸名 ⇒ 比前先剥前缀
      const bare = (id) => (id && id.startsWith(chName + "/") ? id.slice(chName.length + 1) : id);
      const added = new Set((ch.models || []).map((m) => bare(m.id || m.model)));
      const list = res.caps && res.caps.length ? res.caps : (res.models || []).map((id) => ({ id }));
      feeAllData[chName] = { rows: list.map((c) => ({ id: c.id, cap: c.cap_source ? c : null, added: added.has(c.id) })) };
    }
  } catch (e) {
    feeAllData[chName] = { err: `拉取失败：${e.message}` };
  }
  if (feeShowAll.has(chName)) rerenderFees();
}

// rerenderFees 重画费率区（开关状态变了就得重画）：没有缓存过数据时什么都不做。
function rerenderFees() {
  if (renderFees.last) renderFees(renderFees.last);
}

// copyCustomKey 复制某个自定义渠道的**完整** api-key（R119）：面板平时只拿到脱敏串，
// 复制要的是可用凭据 ⇒ 只在用户点下去时才请求 /api/config/custom_channel_key 取一次明文。
// 明文只进剪贴板，不进 DOM、不缓存（与「零 token 落盘」同口径：能不见就不见）。
async function copyCustomKey(name) {
  try {
    const res = await api("/api/config/custom_channel_key", { name });
    if (!res || !res.ok || !res.api_key) { toast("该渠道未配置 api-key"); return; }
    copyText(res.api_key, `渠道 ${name} 的 api-key`);
  } catch (e) {
    toast(`取 api-key 失败：${e.message}`);
  }
}

function renderFees(fees) {
  const box = $("feesBox");
  const channels = fees.channels || [];
  renderFees.last = fees; // 开关重拉后要能原地重画

  if (channels.length === 0) {
    box.innerHTML = `<div class="note">${esc(fees.note || "")}</div>
      <div class="note">${esc(fees.disclaimer || "")}</div>`;
    return;
  }
  let html = `<div class="note">${esc(fees.note || "")}</div>`;
  if (fees.cached_at) html += `<div class="note">费率上次更新：${esc(fees.cached_at)}</div>`;
  if (fees.error) html += `<div class="note" style="color:var(--danger)">${esc(fees.error)}</div>`;

  const UNKNOWN_TIP = "上游未返回，请在客户端自行确认";

  // 能力图标：模型 ID 后的小标记，title 属性提供文字描述。
  // 只展示上游明确声明的能力；未声明的（字段缺失或上游返回 false）不显示图标。
  // tool_calls 不展示：几乎所有模型都支持，图标信息量低。
  const capIcons = (m) => {
    if (!m) return "";
    const caps = [];
    if (m.supports_images) {
      caps.push(`<span class="cap-icon cap-img" title="支持图像输入（多模态视觉）：可直接发送图片给该模型">👁</span>`);
    }
    // 能出图（文生图/图生图，与「能看图」正交）：数据来自 /v1/models 的
    // supports_image_generation 标记（D12），不在前端另做模型名推断。
    if (m.supports_image_generation) {
      caps.push(`<span class="cap-icon cap-gen" title="能出图（文生图 / 图生图）：用 /v1/images/generations 或 /v1/images/edits 调用该模型">🎨</span>`);
    }
    if (m.supports_reasoning) {
      caps.push(`<span class="cap-icon cap-reason" title="支持思考/推理模式：回复前会进行推理（可能含 reasoning_content）">🧠</span>`);
    }
    return caps.length > 0 ? ` <span class="cap-icons">${caps.join("")}</span>` : "";
  };

  // 思考档位标记（issue #96）：模型 ID 后的档位小字标，如 [low·high·max]。
  // 只在上游目录声明时展示（reasoning_efforts 非空），不自行编造。
  const effortTag = (m) => {
    if (!m || !m.reasoning_efforts || !m.reasoning_efforts.length) return "";
    const list = m.reasoning_efforts.join("·") + (m.default_reasoning_effort ? `（默认 ${m.default_reasoning_effort}）` : "");
    return ` <span class="effort-tag" title="思考档位（上游目录声明）：${esc(list)}；客户端传 reasoning_effort 即可调档">[${esc(m.reasoning_efforts.join("·"))}]</span>`;
  };

  // 上下文标记：模型 ID 后的 (1M)/(180K) 小字标。
  // has_context = 上游接口 / 上游边界探测 / 本工具实测 / 用户在面板手填（R119）。
  // tooltip 必须如实标出来源——不把实测/手填冒充成上游官方值，
  // 同时也不埋没它（cline 这类渠道上游根本不返回上下文，只能靠实测）。
  const CAP_SRC_TEXT = {
    api: "上游接口返回",
    probe: "上游实测探测值（非官方声明）",
    measured: "本工具实测值（仅供参考，非上游官方声明）",
    user: "面板手填值（非上游声明）",
  };
  const ctxTag = (m) => {
    if (!m || !m.has_context || !m.context_window) return "";
    // context_source 优先（上下文来源可能与能力来源不同）；老后端无该字段时退回旧口径
    const srcKey = m.context_source || m.cap_source || (m.hand_measured ? "measured" : "api");
    const src = CAP_SRC_TEXT[srcKey] || CAP_SRC_TEXT.api;
    // api 之外（边界探测/实测/手填）都带 *，并用警示色；具体来源写进 title。
    const hand = srcKey === "api" ? "" : "*";
    return ` <span class="ctx-tag${hand ? " hand" : ""}" title="上下文窗口：${fmtTokensCompact(m.context_window)} tokens（${src}）">(${fmtTokensCompact(m.context_window)}${hand})</span>`;
  };

  // 能力文字摘要，拼进模型 tooltip。
  // 措辞说明：能力来源决定「不支持」这三个字能不能说出口（R49/R119）——
  // 上游未声明 ⇒ 只说「未声明」；实测/手填 ⇒ 说「实测不支持」/「手填未勾选」；
  // 压根没探测过 ⇒ 说「未探测」，绝不用默认值冒充结论。
  const capText = (m) => {
    if (!m) return null;
    const srcKey = m.cap_source || (m.hand_measured ? "measured" : "api");
    const noText = { api: "上游未声明", measured: "实测不支持", user: "手填未勾选", unknown: "未探测" }[srcKey] || "上游未声明";
    const yes = [], no = [];
    (m.supports_images ? yes : no).push("图像输入");
    // 「能出图」只是正值标记（渠道维度的路由分类，不是上游能力声明）：
    // 未标记时不写进「未声明」列，免得给每个文本模型加一句无意义的否定。
    if (m.supports_image_generation) yes.push("能出图");
    (m.supports_reasoning ? yes : no).push("思考模式");
    const parts = [];
    if (yes.length) parts.push(`支持：${yes.join("、")}`);
    if (no.length) parts.push(`${noText}：${no.join("、")}`);
    if (m.reasoning_efforts && m.reasoning_efforts.length) {
      parts.push(`思考档位：${m.reasoning_efforts.join("/")}${m.default_reasoning_effort ? `（默认 ${m.default_reasoning_effort}）` : ""}`);
    }
    if (srcKey === "measured") parts.push("（能力与上下文为本工具实测值，仅供参考）");
    if (srcKey === "user") parts.push("（能力与上下文为您在面板手填，本工具不核实其真实性）");
    if (srcKey === "unknown") parts.push("（未探测过能力：可在「自定义模型」里点「导入」拉一次上游 /models）");
    return parts.join("；");
  };

  // 模型 id 的 tooltip：能拿到上下文则按来源展示，否则明确说未知
  const modelTip = (m) => {
    const parts = [`模型：${m.model}`];
    const srcKey = m.context_source || m.cap_source || (m.hand_measured ? "measured" : "api");
    if (m.has_context && m.context_window) {
      const src = srcKey === "api" ? "" : `（${CAP_SRC_TEXT[srcKey]}）`;
      parts.push(`上下文窗口：${fmtTokensCompact(m.context_window)}${src}`);
      if (m.max_tokens) parts.push(`最大输出：${fmtTokensCompact(m.max_tokens)}`);
    } else {
      parts.push("上下文窗口：未知");
      parts.push("最大输出：未知");
      parts.push(srcKey === "unknown" ? "（尚未探测上游，本工具不编造默认值）" : "（上游未提供该信息）");
    }
    const ct = capText(m);
    if (ct) parts.push(ct);
    return parts.join("\n");
  };

  // 单行倍率单元格
  const rateCell = (m) => {
    if (!m) return "";
    if (!m.priced) {
      return `<span class="rate-unknown" title="${esc(UNKNOWN_TIP)}">unknown</span>`;
    }
    if (m.free) {
      return `<span class="rate-free" title="上游标注为免费（x0.00）">✦ Free</span>`;
    }
    // 按次计价（如 DeepAI 的 "N Theos/次"）：不是 token 倍率，直接显示单价。
    if (m.note && /\/次$/.test(m.note)) {
      return `<span class="rate-paid" title="按次计价">${esc(m.note)}</span>`;
    }
    return `<span class="rate-paid">x${m.rate.toFixed(2)}</span>`;
  };

  // 促销标签：使用上游给的颜色（原本被拼在文案里没解析）
  const noteCell = (m) => {
    if (!m || !m.note) return "";
    // 按次计价单价已在倍率列展示，不重复。
    if (/\/次$/.test(m.note)) return "";
    const style = m.color ? ` style="color:${esc(m.color)}"` : "";
    return ` <span class="rate-note"${style}>${esc(m.note)}</span>`;
  };

  // 模型单元格（二开，升级勿丢）：上方为模型名 + 能力/上下文标记，下方为完整模型 ID
  // （含渠道前缀，即客户端添加模型时实际要填的模型名），点击一键复制到剪贴板。
  // 模型名本身也可点击复制完整 ID（官方 v2.6.1 交互），两处 data-mid 语义一致。
  // m.model 来自 /api/fees 是裸名（不带渠道前缀），完整 ID 需拼上 chPrefix（ch.channel）。
  const modelCellHtml = (m, chPrefix) => {
    if (!m) return "";
    const raw = m.model;
    // 短名：去掉渠道前缀（`xxx/name` -> `name`），展示在上行的模型名位置
    const short = raw.includes("/") ? raw.slice(raw.indexOf("/") + 1) : raw;
    // 完整 ID 取服务端给的 m.id（同 /v1/models 口径）：普通渠道是 `<渠道>/<模型>`；
    // 上游 ID 自带命名空间的渠道（cline-free/*）直接透传上游 ID（R59）。
    // 缺字段时退回旧拼接（兼容旧后端）：仅当裸名已以渠道前缀开头时原样保留（防重复）。
    const full = m.id || (chPrefix && !raw.startsWith(`${chPrefix}/`) ? `${chPrefix}/${raw}` : raw);
    const copyTip = `点击复制：${full}`;
    const line = `<div class="mline"><code class="fee-model-copy" data-mid="${esc(full)}" role="button" tabindex="0" title="${esc(modelTip(m))}\n${copyTip}">${esc(short)}</code>${ctxTag(m)}${effortTag(m)}${capIcons(m)}${noteCell(m)}</div>`;
    // 仅当完整ID != 短名时才显示可复制的完整 ID 行，避免裸名模型重复
    const idRow = full !== short
      ? `<span class="full-id" data-mid="${esc(full)}" title="点击复制完整模型 ID：${esc(full)}">${esc(full)}</span>`
      : "";
    return `<div class="mcell">${line}${idRow}</div>`;
  };

  // 渠道多标签：每个渠道一个 tab，panel 内双列模型布局不变（issue：费率表太长）。
  // 记住上次选中的渠道，重渲染后自动恢复（后台刷新不打断用户浏览）。
  if (!renderFees.lastCh) renderFees.lastCh = channels[0].channel;
  // 选中的渠道若已不在列表里（渠道被移除），回退到第一个
  if (!channels.some((c) => c.channel === renderFees.lastCh)) {
    renderFees.lastCh = channels[0].channel;
  }
  const active = renderFees.lastCh;

  html += `<div class="fees-tabs">`;
  for (const ch of channels) {
    const n = (ch.models || []).length;
    const on = ch.channel === active ? " active" : "";
    // 渠道余额角标：取自 state.accounts（与积分汇总条同源），让用户在选择渠道时即可看到
    // 「这个渠道还有多少可用」；单位随渠道计量单位切换（token / 积分，见 tabBalText）。
    const bal = channelCredits(ch.channel);
    const balHtml = bal === null ? ""
      : `<span class="fees-tab-bal" title="${esc(tabBalTitle(bal))}">${esc(tabBalText(bal))}</span>`;
    html += `<button class="fees-tab${on}" data-feech="${esc(ch.channel)}"
      title="${esc(chLabel(ch.channel))}">${esc(chLabel(ch.channel))}<span class="fees-tab-n">${n}</span>${balHtml}</button>`;
  }
  html += `</div>`;

  for (const ch of channels) {
    const models = ch.models || [];
    const hidden = ch.channel !== active ? ' class="hidden"' : '';
    html += `<div class="fees-panel${hidden ? ' hidden' : ''}" data-feepanel="${esc(ch.channel)}">`;
    html += feeChannelAccessHtml(ch); // 自定义渠道才非空：接入点 + Key 一览（R119）
    html += `<table><thead><tr><th>模型</th><th>倍率</th><th>模型</th><th>倍率</th></tr></thead><tbody>`;
    for (let i = 0; i < models.length; i += 2) {
      const m1 = models[i];
      const m2 = models[i + 1];
      const id1 = modelCellHtml(m1, ch.channel);
      const id2 = modelCellHtml(m2, ch.channel);
      html += `<tr><td>${id1}</td><td>${rateCell(m1)}</td>${m2 ? `<td>${id2}</td><td>${rateCell(m2)}</td>` : ""}</tr>`;
    }
    html += `</tbody></table>`;
    // 「显示全部模型」开着就把拉取结果列在表格下面（R122）
    if (feeShowAll.has(ch.channel)) html += feeAllBoxHtml(ch.channel);
    html += `</div>`;
  }

  html += `<div class="note" style="margin-top:8px">${esc(fees.disclaimer || "")}</div>`;
  box.innerHTML = html;
}

// bindFeesTabs 费率渠道标签点击切换（事件委托，绑定一次）。
// 渲染只改 active 类与面板可见性，不重建 DOM，避免滚动位置跳动。
function bindFeesTabs() {
  const box = $("feesBox");
  box.addEventListener("click", (e) => {
    // 模型名点击复制（官方 v2.6.1）：code.fee-model-copy 优先判定，
    // 与下方的 .full-id（二开完整 ID 行）互不冲突、语义一致。
    const code = e.target.closest("code.fee-model-copy");
    if (code && box.contains(code)) {
      copyText(code.dataset.mid, "模型名");
      return;
    }
    // 完整模型 ID 一键复制（二开，升级勿丢）：点费率表每行模型下方的完整ID即复制
    const cpid = e.target.closest && e.target.closest(".full-id");
    if (cpid) {
      copyText(cpid.dataset.mid || cpid.textContent, "模型 ID");
      return;
    }
    // 自定义渠道的接入点 / api-key 一键复制（R119）：key 走按需取明文，不得复制脱敏串
    const urlc = e.target.closest && e.target.closest("code.fee-copy-url");
    if (urlc) {
      copyText(urlc.dataset.copy, "接入点");
      return;
    }
    const keyc = e.target.closest && e.target.closest("code.fee-copy-key");
    if (keyc) {
      copyCustomKey(keyc.dataset.ch);
      return;
    }
    const btn = e.target.closest(".fees-tab");
    if (!btn) return;
    const ch = btn.dataset.feech;
    renderFees.lastCh = ch;
    box.querySelectorAll(".fees-tab").forEach((x) => x.classList.toggle("active", x === btn));
          box.querySelectorAll(".fees-panel").forEach(function (p) {
        if (p.dataset.feepanel === ch) { p.classList.remove("hidden"); }
        else { p.classList.add("hidden"); }
      });
  });
  // 「显示全部模型」开关（R122）：用 change 委托，开关状态存模块级，重渲染不丢。
  // 不得放 click：label 包住 input 时 click 会被 label 转发再冒泡一次，双重切换。
  box.addEventListener("change", (e) => {
    const sw = e.target.closest && e.target.closest("input[data-allmodels]");
    if (sw) toggleFeeAllModels(sw.dataset.allmodels, sw.checked);
  });
  // 键盘可达：模型名支持 Enter/Space 复制（与 role="button" 对应）。
  box.addEventListener("keydown", (e) => {
    if (e.key !== "Enter" && e.key !== " ") return;
    const code = e.target.closest("code.fee-model-copy");
    if (code && box.contains(code)) { e.preventDefault(); copyText(code.dataset.mid, "模型名"); return; }
    const urlc = e.target.closest("code.fee-copy-url");
    if (urlc) { e.preventDefault(); copyText(urlc.dataset.copy, "接入点"); return; }
    const keyc = e.target.closest("code.fee-copy-key");
    if (keyc) { e.preventDefault(); copyCustomKey(keyc.dataset.ch); }
  });
}

// fmtTokensCompact 把 token 数格式化为 1M / 192k 紧凑形式。
//
// ⚠️ 用途边界（2026-10-17 修「同名函数互相覆盖」后确立）：
//   - 本函数（k/M）**只**用于「模型元数据」——上下文窗口、最大输出这类上游以
//     k/M 口径描述的能力值，保持与官方文档一致（131072 -> 131k）。
//   - **额度 / 用量数字**（账号卡片的 Token 计数、明细单元格、平台表）必须用
//     `fmtTokens`（万/亿中文单位）—— 那些数字动辄上亿，`94539k` 用户读不出来。
// 历史：本函数原名 `fmtTokens`，与后面新增的万/亿版**同名**，后者在前、本函数在后，
// 于是本函数静默覆盖了它 ⇒ Token 卡片显示成 `94539k`。改名以消除覆盖。
function fmtTokensCompact(n) {
  if (!n) return "-";
  if (n >= 1000000 && n % 1000000 === 0) return `${n / 1000000}M`;
  if (n >= 1000) return `${Math.round(n / 1000)}k`;
  return String(n);
}

// ---------- 账号操作 ----------
// 签到失败信息友好化：登录态失效形态（401 等）追加可操作指引（#134）。
function friendlyCheckinMsg(m) {
  return /401|unauthorized|登录已失效|登录已过期/i.test(m || "")
    ? m + "（该账号登录已过期，点账号卡片右上角 ⟳ 重新登录）" : m;
}
// checkinToast 签到后的提示文案。
// 为什么不能一律写「签到成功」：Qoder 双区的 campaigns 路径有三个**都是 ok=true** 的结果——
// 真领到（msg「签到成功 +100」）/ 今日已领（msg「今日已领取 +100」）/ 上游还没发可领活动
// （no_campaign，msg 是诊断摘要）。旧文案把第三种也说成「签到成功：上游未下发可领取活动…」，
// 读起来像领到了，是 10-17「签到没实现」误判的来源之一。这里按 msg 区分，绝不越权声称。
//
// 第三档再分「失败」与「暂未领到」：后端在 ok=true 下也可能给出失败形态的 msg
// （如「领取失败 http 400: …」「claim parse: …」），那是**真失败**，说成「暂未领到」
// 等于换了说法的假成功。判据放在兜底分支之前，不给「先被 +N 命中」的机会。
const CHECKIN_FAIL_RE = /失败|http \d{3}|error|无法解析|parse|未知状态|401|403|500/i;
// 第五档「无领取资格」（2026-10-18 用户实测定性）：该活动由**上游按账号授予资格**，
// 不是每个号都有；没资格的号在官方客户端里同样看不到入口。后端会直说「该账号无积分
// 领取活动资格……不是本工具的问题，重试无意义」。
// 为什么必须单独成档：这条 msg 既不含「失败」也不含错误码，会落到兜底分支被说成
// 「暂未领到」，再叠加下面那句「窗口内会自动重试」——对一个永远不会有结果的账号，
// 等于让用户一直等一个不会发生的事。这正是「以为工具没实现」的最后一处来源。
const CHECKIN_NO_ELIGIBILITY_RE = /无积分领取活动资格|无领取资格/;
function checkinToast(r) {
  const msg = r.msg || "";
  if (!r.ok) return `签到：${friendlyCheckinMsg(msg)}`;
  if (/^今日已领取/.test(msg)) return `今日已领过：${msg}（剩余 ${r.remain}）`;
  // 注意「领取失败 http 400」里也可能带数字，故失败判据必须先于「含 +N」判据。
  if (CHECKIN_NO_ELIGIBILITY_RE.test(msg)) return `无领取资格：${msg}`;
  if (CHECKIN_FAIL_RE.test(msg)) return `签到失败：${friendlyCheckinMsg(msg)}`;
  if (/^签到成功/.test(msg) || /\+-?\d+/.test(msg)) return `签到成功：${msg}（剩余 ${r.remain}）`;
  return `暂未领到：${msg}（剩余 ${r.remain}）`;
}
async function checkin(uid) {
  try {
    const r = await api("/api/account/checkin", { uid });
    // 无资格优先于「可重试」：该状态 retryable 仍为 true（上游可能在当天补发资格，
    // 窗口内重试是免费的），但对**当前**这个账号说「会自动重试」会让人白等，
    // 故这里明说「无需重试」并点出这不是工具故障。
    if (CHECKIN_NO_ELIGIBILITY_RE.test(r.msg || "")) {
      toast(`无领取资格：${r.msg}`);
    } else if (!r.ok && r.retryable) {
      // 未达成且可重试（活动尚未创建/上游瞬时故障）：说明会自动重试，避免用户看到
      // 「无可用签到活动」误以为失败。⚠️ 重试窗口不是全渠道都有：只有 Qoder 双区配了
      // `CheckinRetryUntil`（10:00–12:00 每分钟重试，见 main.go），其余渠道（含 ModelScope）
      // 只能在下一个签到时段重跑——对它们承诺「窗口内每分钟重试」是假话。
      const acc = (state.accounts || []).find((x) => x.uid === r.uid) || {};
      const hint = acc.group === "qodercn" || acc.group === "qodercom"
        ? "10:00–12:00 窗口内会自动重试"
        : "将在下一个签到时段重试";
      toast(`暂未领到：${r.msg}（${hint}）`);
    } else {
      toast(checkinToast(r));
    }
    delete detailCache[uid]; // 签到改变余额，旧明细缓存会与新顶层打架
    loadState();
  } catch (e) { toast(e.message); }
}

async function toggleCheckinPaused(uid, paused) {
  try {
    await api("/api/account/checkin_disabled", { uid, disabled: paused });
    toast(paused ? "已暂停该账号签到" : "已恢复该账号签到");
    loadState();
  } catch (e) { toast(e.message); }
}

async function refreshOne(uid) {
  try {
    const r = await api("/api/account/refresh", { uid });
    // 单位随账号切换：token 计量渠道（如 ZCode）不叫「积分」（否则上亿 token 被读成积分）。
    const acc = (state.accounts || []).find((x) => x.uid === uid);
    // 文案随渠道术语走（ModelScope 站内叫「魔粒」），而不是写死「积分」。
    toast(acc && acc.credits_unit === "token"
      ? `刷新成功：剩余 ${fmtTokens(r.remain)} tokens`
      : `刷新成功：剩余${creditTermWord(creditTermOf(acc))} ${r.remain}`);
    delete detailCache[uid]; // 顶层已更新，旧明细缓存须作废，否则「新顶层+旧弹层」
    loadState();
  } catch (e) { toast(e.message); }
}

async function toggleDisable(uid, currentlyDisabled) {
  const action = currentlyDisabled ? "启用" : "停用";
  confirmDialog(`确定${action}该账号？${currentlyDisabled ? "" : "停用后路由不会分配给该账号。"}`, async () => {
    try {
      await api("/api/account/disable", { uid, disabled: !currentlyDisabled });
      toast(`账号已${action}`);
      loadState();
    } catch (e) { toast(e.message); }
  });
}

function removeAcct(uid) {
  confirmDialog("确定删除该账号？删除后需重新登录。", async () => {
    try {
      await api("/api/account/remove", { uid });
      toast("账号已删除");
      loadState();
    } catch (e) { toast(e.message); }
  });
}

// ---------- 批量操作 ----------
async function checkinAll() {
  $("btnCheckinAll").disabled = true;
  try {
    const r = await api("/api/account/checkin_all", {});
    detailCache = {}; // 批量签到改变余额，全部明细缓存作废
    const ok = (r.results || []).filter((x) => x.ok).length;
    const pending = (r.results || []).filter((x) => !x.ok && x.retryable).length;
    const paused = (r.results || []).filter((x) => x.paused).length;
    const skip = (state.accounts || []).filter((a) => noExplicitCheckin(a.group)).length;
    const total = (r.results || []).length + skip;
    const parts = [skip ? `成功 ${ok} / ${total}（${skip} 个无签到活动跳过）` : `成功 ${ok} / 共 ${total}`];
    if (paused) parts.push(`${paused} 个已暂停签到`);
    if (pending) parts.push(`${pending} 个未领到将在窗口内自动重试`);
    toast(`批量签到完成：${parts.map(friendlyCheckinMsg).join("；")}`);
    loadState();
  } catch (e) { toast(e.message); } finally {
    $("btnCheckinAll").disabled = false;
  }
}

async function refreshAll() {
  $("btnRefreshAll").disabled = true;
  try {
    const r = await api("/api/account/refresh_all", {});
    detailCache = {}; // 顶层已全部更新，全部明细缓存作废
    // 无积分概念的渠道（oczen/cline/自定义）后端不参与统计，无需前端再补偿数
    toast(r.busy ? "已有刷新任务进行中"
      : r.failed > 0 ? `积分刷新完成：成功 ${r.ok} / 失败 ${r.failed}`
      : `积分刷新完成：全部成功（${r.ok} 个）`);
    loadState();
  } catch (e) { toast(e.message); } finally {
    $("btnRefreshAll").disabled = false;
  }
}

// ---------- 登录 ----------
let pendingChannel = null;
// 待执行动作："login" = 打开浏览器登录，"import" = 从本机客户端导入。
// 小浣熊两种都支持，由弹窗里的两个按钮分别设定。
let pendingAction = "login";
// 无手动签到渠道的登录提示差异文案（国际版会自动领日活奖励）。
const NO_CHECKIN_LOGIN_HINT = {
  workbuddyai: "（无需手动签到，定时自动对话保活并领取日活奖励）",
  qwenwork: "（每日积分服务端 00:00 自动发放；若浏览器已登录千问办公则全自动完成，否则需扫码一次）",
  monkeycode: "（凭据来自本机已登录的 MonkeyCode 客户端；上游无续期接口，客户端重新登录后需再次导入）",
  raccoon: "（支持「网页版登录」与「从客户端导入」两种方式；access_token 约 1 小时，本工具会自动续期，上游刷新时会轮换 refresh_token）",
  loomy: "（凭据来自本机已登录的 Loomy 客户端；上游无续期接口，约 14 天后需重新登录并再次导入）",
  glm: "（登录后请按下方指引复制 refresh_token 粘贴回来）",
  cline: "（无需登录：在 app.cline.bot 注册账号，Account / API Keys → Create API Key 后粘贴即可；Key 不过期也不轮换）",
  officeace: "（凭据来自本机已登录的 OfficeAce 客户端；每日签到的临时凭据约 2 小时有效，本工具会自动续期）",
  minimax: "（设备码授权：点「浏览器登录」后在新页面确认授权，本工具会自动轮询直到完成；可重复添加多个账号）",
  lobsterai: "（本机回调授权：点「浏览器登录」后在有道页面完成登录，浏览器会跳回本机完成授权；支持多个账号）",
  zcode: "（设备授权：点「浏览器登录」后在智谱页面完成授权，本工具会轮询直到完成；⚠️ 本渠道的积分领取依赖网页验证码，本工具不自动领取）",
  gemini: "（本机回调授权：点「浏览器登录」后完成 Google 账号授权，浏览器会跳回本机；支持多个账号。⚠️ 额度以「配额窗口剩余百分比」呈现，不是积分数）",
  codearts: "（PKCE 授权：点「浏览器登录」后在华为云授权页完成授权，浏览器会跳回本机；支持多个账号。⚠️ 免费额度按 UTC+8 自然日重置）",
};
function promptLogin(channel) {
  pendingChannel = channel;
  const name = chLabel(channel);
  pendingAction = isImportLocal(channel) ? "import" : "login";
  // 「账号标识」输入行：只对**上游不提供稳定身份字段**的渠道显示（当前是 CodeArts）。
  // 为什么要把区分账号的责任交给用户：上游不回传任何身份信息，账号 ID 只能落到每次新签发的
  // 临时凭据上 ⇒ 既无法区分多个账号、重复登录又会被写成新条目（见 docs/渠道接入备忘.md）。
  const labelRow = $("lcLabelRow");
  if (labelRow) {
    const need = channel === "codearts";
    labelRow.classList.toggle("hidden", !need);
    if (need) {
      const inp = $("lcAccountLabel");
      if (inp) inp.value = "";
    }
  }
  // 次按钮默认隐藏，只在「两条路都通」的渠道（小浣熊）里显示。
  const altBtn = $("btnLoginAlt");
  altBtn.classList.add("hidden");
  altBtn.onclick = null;

  // ModelScope 两区（D4）：授权 = 面板粘贴 `ms-` Access Token，没有 CDP、没有扫码、
  // 也没有 cookie 换 token 的路 —— 这里直接弹 token 层（与 comate/lingxi 的粘贴入口同构）。
  // 区域文案必须按渠道切换：两区 token 不通用，贴错只会在首次对话才暴露成 401。
  if (isModelScopeCh(channel)) {
    openMsDialog(channel);
    return;
  }

  // ChatGPT Web（票 05）：凭据 = 网页会话的 Cookie 族 + Authorization，两段都要粘。
  // 没有 CDP / 扫码路径（CDP 只能拉起网关机上的浏览器），直接弹粘贴层。
  if (channel === "chatgpt") {
    openChatGPTPasteDialog();
    return;
  }

  // DeepAI Code：本票只有「粘贴 API Key」一条入口（浏览器登录/粘贴回调/桌面凭据导入是
  // 后续票的交付物，届时在同一个弹层里加分段）。没有 CDP/扫码路径：凭证是桌面端签发的
  // API Key，不是网页会话 Cookie。
  if (channel === "deepai") {
    openDeepAIDialog();
    return;
  }

  // OfficeAce（华为云果办）：主按钮走自助 OAuth（打开华为云授权页），
  // 次按钮回退到「从本机 OfficeAce 客户端导入」。
  if (channel === "officeace") {
    pendingAction = "login";
    $("lcTitle").textContent = "添加 OfficeAce 账号";
    $("lcMsg").innerHTML = `点击「浏览器登录」将打开<b>华为云授权页</b>，用你的华为账号登录后，`
      + `本工具会自动捕获凭据并添加账号（无需安装 OfficeAce 桌面端）。`
      + `也可以点「从客户端导入」直接读取本机已登录的 OfficeAce 桌面端凭据。`
      + `<div class="glm-warn" style="margin-top:10px">`
      + `<div class="glm-warn-title">提示</div>`
      + `对话走不过期的网关凭据；每日签到的临时凭据约 2 小时有效，本工具会自动续期。`
      + `若同一账号的 refresh_token 被本工具与桌面端共用可能互踢，需在本工具单独登录一次。`
      + `</div>`;
    $("btnLoginConfirm").textContent = "浏览器登录";
    altBtn.textContent = "从客户端导入";
    altBtn.classList.remove("hidden");
    altBtn.onclick = () => { pendingAction = "import"; confirmLogin(); };
    $("loginConfirmOverlay").classList.remove("hidden");
    return;
  }

  // 网页版登录渠道：主按钮走「拉起浏览器 + 自动捕获凭据」，次按钮回退到本机客户端导入。
  if (hasWebLogin(channel)) {
    pendingAction = "login";
    $("lcTitle").textContent = "添加 " + name + " 账号";
    if (channel === "raccoon") {
      // 小浣熊：主按钮走「授权链接 + 粘贴回调」（startRaccoonLoginEntry）——
      // 登录发生在用户自选的浏览器实例里，多账号互不挤登录态；网关无桌面也能用。
      // 次按钮回退「从客户端导入」。
      $("lcMsg").innerHTML = `点击「登录小浣熊」会生成一条<b>一次性授权链接</b>：把它粘贴到`
        + `<b>任意浏览器实例</b>（新开窗口 / 无痕窗 / 独立 profile 均可）打开并登录，`
        + `登录后把地址栏里 <code>office-raccoon://</code> 开头的整条 URL 复制回来提交即可。`
        + `<div class="glm-warn" style="margin-top:10px">`
        + `<div class="glm-warn-title">⚠️ 多账号必读</div>`
        + `每个浏览器实例只保留一个小浣熊登录态：<b>换新实例登录新账号</b>，`
        + `不会挤掉已登录账号（同一实例里登第二个号才会互踢）。`
        + `登录发生在这条链接指向的实例里，与网关是否在无桌面环境无关。`
        + `</div>`
        + `也可以改用「从客户端导入」：直接读取本机已登录客户端的凭据。`;
      $("btnLoginConfirm").textContent = "登录小浣熊";
      altBtn.textContent = "从客户端导入";
      altBtn.classList.remove("hidden");
      altBtn.onclick = () => { pendingAction = "import"; confirmLogin(); };
      $("loginConfirmOverlay").classList.remove("hidden");
      return;
    }
    if (channel === "teleagent") {
      // TeleAgent：CDP 捕获官方网页登录后的 operationToken（internal/login_teleagent）。
      // 桌面端 X-Token 粘贴保留为兜底：桌面 token 用系统钥匙串加密，本工具不读取。
      $("lcMsg").innerHTML = `点击「浏览器登录」会打开一个<b>独立的浏览器窗口</b>并前往 TeleAgent 官方登录页，`
        + `请在其中正常登录（扫码 / 手机号均可）。登录成功后本工具会自动捕获凭据并添加账号，`
        + `之后由本工具自动续期，不需要再填客户端 token。`
        + `<div class="glm-warn" style="margin-top:10px">`
        + `<div class="glm-warn-title">⚠️ 与官方桌面端互踢</div>`
        + `本工具会自动刷新 token；官方桌面端若同时使用会被顶下线。`
        + `想复用桌面端凭据时，可点下方「粘贴桌面端 X-Token」；桌面端 token 用系统钥匙串加密，本工具不读取。`
        + `</div>`;
      $("btnLoginConfirm").textContent = "浏览器登录";
      altBtn.textContent = "粘贴桌面端 X-Token";
      altBtn.classList.remove("hidden");
      altBtn.onclick = () => {
        $("loginConfirmOverlay").classList.add("hidden");
        openTeleAgentDialog();
      };
      $("loginConfirmOverlay").classList.remove("hidden");
      return;
    }
    if (channel === "loomy") {
      // Loomy 的机制与小浣熊不同：不拉浏览器、不捕获凭据，而是由本工具在**面板里**弹一个
      // 短信表单（R180：以前是网关机上的 127.0.0.1 引导页，跨机/手机网关下用户打不开），
      // 用户在弹层里填手机号 + 短信验证码（见 internal/login_loomy）。
      // 另外它**没有 refresh 端点**，所以不存在「互踢 / 自动续期」那一段说明。
      $("lcMsg").innerHTML = `点击「登录${name}」会在<b>本面板里</b>打开一个短信登录弹层，`
        + `请在其中输入手机号、接收并填写短信验证码，登录完成后本工具会自动保存账号。`
        + `<div class="glm-warn" style="margin-top:10px">`
        + `<div class="glm-warn-title">⚠️ 关于登录有效期</div>`
        + `Loomy 的登录态<b>约 14 天</b>到期，且上游<b>没有刷新接口</b> —— `
        + `到期后需要重新点「登录${name}」再登一次，或改用「从客户端导入」重新读取已登录客户端的凭据。`
        + `</div>`
        + `也可以改用「从客户端导入」：直接读取本机已登录客户端的凭据。`;
      $("btnLoginConfirm").textContent = "登录" + name;
      altBtn.textContent = "从客户端导入";
      altBtn.classList.remove("hidden");
      altBtn.onclick = () => { pendingAction = "import"; confirmLogin(); };
      $("loginConfirmOverlay").classList.remove("hidden");
      return;
    }
    if (channel === "lingxi") {
      // WPS 灵犀：CDP 捕获 www.wps.cn 登录后的 wps_sid（internal/login_lingxi）。
      // 与 comate 完全同形（主按钮拉浏览器自动捕获，次按钮弹粘贴框）；
      // ⚠ 验证走灵犀侧 plans 端点（lingxi.ValidateSID），不是 comate 的 /models。
      $("lcMsg").innerHTML = `点击「浏览器登录」会打开一个<b>独立的浏览器窗口</b>并前往 WPS 官网，`
        + `请在其中正常登录你的 WPS 账号（扫码 / 手机号 / 微信均可），`
        + `登录完成后本工具会自动捕获 wps_sid 并添加账号（验证走灵犀侧，要求灵犀已开通）。`
        + `<div class="glm-warn" style="margin-top:10px">`
        + `<div class="glm-warn-title">⚠️ 关于 wps_sid 有效期</div>`
        + `wps_sid 是登录 Cookie，<b>不参与自动续期</b>：在官网主动退出登录或修改密码后可能失效。`
        + `失效后账号卡片会出现 ⟳ 入口，点它重新走一遍本流程即可恢复。`
        + `</div>`
        + `也可以点「粘贴 wps_sid」：在已登录 lingxi.kdocs.cn 的浏览器里按 F12 复制该 Cookie 后粘入（效果等价）。`;
      $("btnLoginConfirm").textContent = "浏览器登录";
      altBtn.textContent = "粘贴 wps_sid";
      altBtn.classList.remove("hidden");
      altBtn.onclick = () => {
        $("loginConfirmOverlay").classList.add("hidden");
        $("lingxiSidInput").value = "";
        $("lingxiErr").textContent = "";
        $("lingxiOverlay").classList.remove("hidden");
        setTimeout(() => $("lingxiSidInput").focus(), 30);
      };
      $("loginConfirmOverlay").classList.remove("hidden");
      return;
    }
    $("lcMsg").innerHTML = `点击「登录${name}」会打开一个<b>独立的浏览器窗口</b>（不影响你日常浏览器的登录态），`
      + `请在其中正常登录（扫码 / 手机号 / 微信均可），登录完成后本工具会自动捕获凭据并保存账号。`
      + `<div class="glm-warn" style="margin-top:10px">`
      + `<div class="glm-warn-title">⚠️ 关于登录态互踢</div>`
      + `本工具会用捕获到的凭据<b>自动续期</b>（上游刷新时会轮换 refresh_token）。`
      + `若你把这个账号的凭据<b>同时</b>用在本工具和浏览器 / 官方客户端上，两边会争抢同一个 refresh_token，`
      + `可能出现<b>其中一侧被挤下线</b>的情况（上游可能对同一账号限制单会话）。`
      + `想两边同时用，请在本工具里点「登录${name}」<b>单独登录一次</b>（本流程新建独立会话），`
      + `而不是从浏览器复制凭据粘进来。`
      + `</div>`
      + `也可以改用「从客户端导入」：直接读取本机已登录客户端的凭据。`;
    $("btnLoginConfirm").textContent = "登录" + name;
    altBtn.textContent = "从客户端导入";
    altBtn.classList.remove("hidden");
    altBtn.onclick = () => { pendingAction = "import"; confirmLogin(); };
    $("loginConfirmOverlay").classList.remove("hidden");
    return;
  }

  // 粘贴凭据型渠道（Cline）：弹专用输入框，而不是「打开浏览器登录」。
  // Cline 的凭据是官方 API Key，创建动作发生在 app.cline.bot 网页里，本工具无法代劳，
  // 所以这里没有轮询/回调，只有一次「验证 + 落盘」（后端只调 /api-keys，零 token 消耗）。
  if (isPasteKey(channel)) {
    if (channel === "comate") {
      // Comate 有 CDP 自动登录（拉浏览器 → 登录 → 捕获 wps_sid），默认走这条；
      // 弹层里仍保留手工粘贴入口，供无桌面环境（NAS）或自动失败时兜底。
      openComateDialog();
      return;
    }
    $("clineKeyInput").value = "";
    $("clineErr").textContent = "";
    $("clineWarn").classList.add("hidden");
    $("clineOverlay").classList.remove("hidden");
    setTimeout(() => $("clineKeyInput").focus(), 30);
    return;
  }
  // 纯导入型渠道：文案与动作都不同（读本机客户端凭据，而不是打开浏览器登录）。
  if (isImportLocal(channel)) {
    $("lcTitle").textContent = "导入 " + name + " 账号";
    $("lcMsg").textContent = `将读取本机已登录的${name}客户端凭据并保存到 wild-work（不会修改客户端本身）。`
      + `若提示未找到凭据，请先打开并登录${name}客户端后重试。${NO_CHECKIN_LOGIN_HINT[channel] || ""}`;
    $("btnLoginConfirm").textContent = "导入";
    $("loginConfirmOverlay").classList.remove("hidden");
    return;
  }
  // CodeArts：授权页必须避开日常浏览器里的华为云登录态（否则永远被授权成已登录的那个账号），
  // 后端会用**无痕窗口**打开；同时需要用户填「账号标识」来区分多个华为账号。
  if (channel === "codearts") {
    $("lcTitle").textContent = "添加 CodeArts 账号";
    $("lcMsg").innerHTML = `点击「登录 CodeArts」会打开一个<b>无痕浏览器窗口</b> —— `
      + `无痕会话不带日常浏览器的华为云登录态（否则你只会被授权成<b>已登录的那个</b>账号）。`
      + `请在其中登录<b>你想要添加的那个</b>华为账号。`
      + `<div class="glm-warn" style="margin-top:10px">`
      + `<div class="glm-warn-title">为什么要填「账号标识」</div>`
      + `华为云不回传账号身份信息，本工具无法自动分辨「同一账号重新登录」与「另一个账号」。`
      + `所以：<b>留空</b> = 覆盖已有的 CodeArts 账号；<b>填写</b>（例如"工作号"）= 作为独立账号并存。`
      + `以后重登同一个账号时填<b>同一个标识</b>，就会覆盖它而不是再新增一个。`
      + `</div>`;
    $("btnLoginConfirm").textContent = "登录 CodeArts";
    $("loginConfirmOverlay").classList.remove("hidden");
    return;
  }
  $("lcTitle").textContent = "添加 " + name + " 账号";
  // 此处只会收到内建渠道名（自定义渠道走设置弹层，不经 promptLogin），
  // 故直接查内建名单，不走动态判定的 noExplicitCheckin()。
  $("lcMsg").textContent = NO_EXPLICIT_CHECKIN.has(channel)
    ? `点击「登录${name}」将打开浏览器窗口，请按照指示正常登录${name}账号，登录成功后关闭浏览器窗口即可。${NO_CHECKIN_LOGIN_HINT[channel] || ""}`
    : `点击「登录${name}」将打开浏览器窗口，请按照指示正常登录${name}账号，登录成功后关闭浏览器窗口即可。`;
  $("btnLoginConfirm").textContent = "登录" + name;
  $("loginConfirmOverlay").classList.remove("hidden");
}
function confirmLogin() {
  $("loginConfirmOverlay").classList.add("hidden");
  if (!pendingChannel) return;
  // 按 pendingAction 分发：小浣熊两种动作都支持，不能只看渠道是否属于导入型。
  if (pendingAction === "import") importLocal(pendingChannel);
  else if (pendingChannel === "officeace") startOfficeAceWebLogin();
  else startLogin(pendingChannel, loginLabelValue());
}

// loginLabelValue 读取登录弹窗里的「账号标识」：只对需要它的渠道（CodeArts）有意义，
// 其余渠道那一行是隐藏的，恒返回空串。
function loginLabelValue() {
  const row = $("lcLabelRow");
  if (!row || row.classList.contains("hidden")) return "";
  const inp = $("lcAccountLabel");
  return inp ? inp.value.trim() : "";
}

// importLocal 从本机已登录的官方客户端导入凭据（MonkeyCode / 小浣熊 / Loomy）。
// note 只在有降级时非空（如某个凭据文件没读到）—— 必须显示出来，
// 否则用户只看到"已导入成功"，等积分不显示时才发现。
async function importLocal(channel) {
  try {
    const r = await api("/api/account/import_local", { channel });
    const head = `已导入 ${chLabel(channel)} 账号 ${r.uid || ""}`;
    if (r.note) toast(`${head}。${r.note}`, 8000);
    else toast(head);
    await loadState();
  } catch (e) {
    toast(e.message);
  }
}

async function startLogin(channel, accountLabel, proxy) {
  // 粘贴型渠道（ModelScope 两区 / ChatGPT Web）没有后端登录编排：直接用同一个粘贴层，
  // 否则 ⟳ 会打 /api/login/start 并报 unknown login provider（死按钮）。
  if (isModelScopeCh(channel)) return promptLogin(channel);
  if (channel === "chatgpt") return promptLogin(channel);
  // 小浣熊是「授权链接 + 粘贴回调」（startRaccoonLinkLogin）或 CDP 接管
  // （startRaccoonBrowser）：两者都不走 /api/login/start 的后端编排 ——
  // 那条链会让后端在网关机上拉浏览器（无桌面环境必然报"未找到 Edge/Chrome"）。
  // 必须在打 /api/login/start **之前**分派，否则请求已经发出去、后端已经报错。
  if (channel === "raccoon") return startRaccoonLoginEntry();
  // 渠道分派：OfficeAce 是**两步**流程（华为云授权码 + 云端轮询捕获），专属入口是
  // startOfficeAceWebLogin（→ POST /api/login/officeace_auto）。它与下面
  // `POST /api/login/start` 的形态不同——后者一次调用就返回 auth_url，且后端
  // StartLoginFor 不会为 officeace 拉起轮询。这里收口成一个入口，卡片上的 ⟳
  // 与「添加账号」都走同一条路，避免再出现「前端能点、后端不认」的死按钮。
  // （2026-10-18：卡片 ⟳ 曾直接 startLogin('officeace') 而只弹 unknown login provider。）
  if (channel === "officeace") return startOfficeAceWebLogin();
  try {
    // proxy：账号级出口（仅 deepai 消费）。登录那一刻账号还不存在，后端先暂存、
    // 等凭据换回来再随账号落盘 —— 所以必须带在 start 上，而不是落盘之后再补。
    const r = await api("/api/login/start", { channel, account_label: accountLabel || "", proxy: proxy || "" });
    const url = r.auth_url;
    // Loomy（R180）：表单由面板承载，auth_url 恒为空 ⇒ 必须在「无链接」判定**之前**分流。
    // ⚠️ 必须同时起轮询：账号是后端在 pollLogin 里落盘并刷新的，前端不起轮询就永远停在
    // 「正在保存账号…」（真机踩到：账号已入库、面板不刷新、弹层不关）。
    if (channel === "loomy") { openLoomyDialog(); startLoginPoll(); return; }
    if (!url) { toast("无法获取登录链接"); return; }
    $("loginTitle").textContent = `添加 ${chLabel(channel)} 账号`;
    // 三种情形（顺序即优先级）：
    //  ① 后端已用**无痕窗口**拉起（CodeArts）—— 绝不能 window.open：那会在日常浏览器里再开一个
    //     带登录态的标签页，用户又会被授权成老账号，无痕那一步就白做了；
    //  ② 网页版登录渠道（glm / 小浣熊 / TeleAgent）—— 后端用独立 profile + CDP 拉起，同理不能 open
    //     （那个标签页没有调试端口，捕获不到）；
    //  ③ 其余渠道 —— 由前端 window.open 打开（它们不需要隔离登录态）。
    if (r.backend_opened) {
      $("loginMsg").textContent = `已为你打开一个**无痕窗口**，请在其中完成 ${chLabel(channel)} 登录；`
        + `登录完成后无需任何操作，本工具会自动添加账号。`;
    } else if (hasWebLogin(channel)) {
      $("loginMsg").textContent = `已为你打开一个独立的浏览器窗口，请在其中完成${chLabel(channel)}登录；`
        + `登录完成后无需任何操作，本工具会自动捕获凭据并添加账号。`;
    } else {
      $("loginMsg").textContent = "请在浏览器新窗口中完成登录…";
      window.open(url, "_blank", "noopener,noreferrer");
    }
    $("loginOverlay").classList.remove("hidden");
    $("btnCopyUrl").dataset.url = url;
    // 2026-10-18（H9）：后端告知这次登录是否需要轮询。
    // 改造前这里**无条件** startLoginPoll()，而 GLM 属于「只给链接、不跑流程」的渠道
    // （后端不置 loginBusy、不起 pollLogin）⇒ 轮询看到 login_busy=false 便提示
    // 「登录完成，正在同步账号…」，实际什么都没发生 —— 假成功。
    // 现在只有真发起登录流程的渠道才轮询；只给链接的渠道引导用户改用粘贴入口。
    if (r.needs_poll === false) {
      $("loginMsg").textContent = "已为你打开登录页。请按页面提示登录后，"
        + "从浏览器 Cookie 中取出 refresh_token 粘贴到下方，再点「提交」。";
      window.open(url, "_blank", "noopener,noreferrer");
      return;
    }
    // 手动回调兜底（LobsterAI / CodeArts / TraeWork，R96③/R97/#98）。
    // LobsterAI 的上游 portal **只认** http://127.0.0.1:<port>/auth/callback
    // （hostname 严格等于 127.0.0.1，否则它丢弃该地址、改发 lobsterai:// deep-link，
    // 见 docs/决议项.md R97）；TraeWork 的回调写死 127.0.0.1:<随机端口> 且监听只有
    // 5 分钟寿命（issue #98）。所以浏览器与网关不同机（或监听超时）时，浏览器会停在
    // 一条打不开的 127.0.0.1 页面上 —— 那条 URL 里就有凭据：把它粘回来即可
    // （后端解析出 code/token 自行换凭据）。
    // 想全自动：把该端口固定（config.login.lobsterai_callback_port）并在浏览器所在机器上
    // 建一条 `ssh -L 127.0.0.1:<port>:127.0.0.1:<port> <网关>` 转发，之后无需粘贴。
    if (r.manual_callback) {
      $("lcCallbackHint").textContent =
        "登录完成后若浏览器停在一条打不开的 127.0.0.1 地址上（上游只允许回调到 127.0.0.1，"
        + "从别的机器打开面板时必然如此）：把那条完整 URL（含 ? 之后的全部参数）复制到下面提交，网关会立刻换取凭据。"
        + "浏览器与网关同一台机器时无需理会此项；若已在浏览器所在机器建好端口转发，也会自动完成。";
      $("lcCallbackRow").classList.remove("hidden");
    } else {
      $("lcCallbackRow").classList.add("hidden");
      $("lcCallbackUrl").value = "";
    }
    startLoginPoll();
  } catch (e) {
    toast(e.message);
  }
}

async function cancelLogin() {
  try {
    // 仅在 OfficeAce 流程进行中才调它的取消端点（否则对其它渠道是无谓的 400 噪音）。
    if (oaPoll) { stopOfficeAcePoll(); cancelOfficeAceLogin(); }
    await api("/api/login/cancel", {});
    stopLoginPoll();
    $("loginOverlay").classList.add("hidden");
    toast("登录已取消");
  } catch (e) { toast(e.message); }
}

// ---- OfficeAce 自助登录（华为云 OAuth 授权码 + PKCE）----
let oaPoll = null;
async function startOfficeAceWebLogin() {
  try {
    const r = await api("/api/login/officeace_auto", {});
    const url = r.auth_url;
    if (!url) { toast("无法获取登录链接"); return; }
    $("loginTitle").textContent = "添加 OfficeAce 账号";
    $("loginMsg").textContent = "已在本设备新标签页打开华为云授权页，请在其中登录并授权；"
      + "完成后本工具会自动捕获凭据（捕获走云端轮询，与在哪台设备打开无关）。"
      + "若浏览器拦截了弹窗未打开，可点「复制链接」手动打开。";
    $("loginOverlay").classList.remove("hidden");
    $("btnCopyUrl").dataset.url = url;
    if (r.warning) toast(r.warning, 6000);
    // 在用户当前设备打开授权页（与其它渠道一致）。
    // 注意：带 noopener 时 window.open 的返回值**恒为 null**（MDN windowFeatures），
    // 不能拿它判断是否被弹窗拦截（否则每次登录都误报「被拦截」）。故：先开、后断链——
    // 不带 feature 打开才能拿到窗口句柄，随后手动置 opener=null 兼顾安全。
    const w = window.open(url, "_blank");
    if (w) {
      try { w.opener = null; } catch (e) { /* 跨域时可能被拒，忽略 */ }
    } else {
      toast("浏览器拦截了弹窗，请点「复制链接」手动打开", 6000);
    }
    startOfficeAcePoll();
  } catch (e) {
    toast(e.message);
  }
}

function startOfficeAcePoll() {
  stopOfficeAcePoll();
  oaPoll = setInterval(async () => {
    try {
      const st = await api("/api/login/officeace_auto_status");
      if (st.status === "done") {
        stopOfficeAcePoll();
        $("loginOverlay").classList.add("hidden");
        toast(`OfficeAce 账号已添加${st.nickname ? "：" + st.nickname : ""}`);
        await loadState();
        refreshFees();
      } else if (st.status === "failed" || st.status === "expired") {
        stopOfficeAcePoll();
        toast(st.error || "OfficeAce 登录失败", 8000);
      } else if (st.status === "canceled" || st.status === "idle") {
        stopOfficeAcePoll();
      }
    } catch (e) { /* 忽略瞬时错误 */ }
  }, 2000);
}

function stopOfficeAcePoll() {
  if (oaPoll) { clearInterval(oaPoll); oaPoll = null; }
}

function cancelOfficeAceLogin() {
  stopOfficeAcePoll();
  api("/api/login/officeace_auto_cancel", {}).catch(() => {});
}

function copyUrl() {
  const url = $("btnCopyUrl").dataset.url;
  if (!url) { toast("暂无链接"); return; }
  // 必须走 copyText：局域网 http:// 是非安全上下文，navigator.clipboard 被浏览器
  // 直接禁用，需降级 execCommand（与顶栏 API-Key 复制同一 helper）。
  copyText(url, "链接");
}

// 手动提交授权回调地址（局域网/远程兜底，只对 manual_callback=true 的渠道显示，
// 当前是 CodeArts、LobsterAI 与 TraeWork）。
// 语义：只把 code 交给网关换凭据，用户不需要交出任何 token。
async function submitCallback() {
  const url = ($("lcCallbackUrl").value || "").trim();
  if (!url) { toast("请先粘贴浏览器地址栏里的完整 URL"); return; }
  // 小浣熊判定不依赖 pendingChannel（它可能被中途的其它点击改写导致提交静默走错通道）：
  // 内容是 JWT/xhx_token ⇒ 必走 raccoon 专用提交；是 office-raccoon:// 深链且 raccoon
  // 弹层开着（登录标题含"授权链接"）⇒ 同样走 raccoon。
  if (url.startsWith("office-raccoon://")) {
    const isRaccoonFlow = ($("loginTitle").textContent || "").includes("授权链接");
    if (isRaccoonFlow || pendingChannel === "raccoon") return submitRaccoonCallback();
  } else if (url.startsWith("eyJ")) {
    return submitRaccoonCallback();
  }
  try {
    await api("/api/login/callback", { url });
    $("lcCallbackUrl").value = "";
    $("lcCallbackHint").textContent = "已提交，正在换取凭据…";
  } catch (e) {
    // 保留弹层与已填内容：端口粘错、缺 code 这类错误下登录流程往往仍在进行，
    // 用户需要就地改正后重试（关掉弹层等于把输入丢了）。
    // 真正的终态失败（授权被拒/超时）由 2s 状态轮询统一收尾，避免重复提示。
    $("lcCallbackHint").textContent = "提交失败：" + e.message;
  }
}

// ---------- Loomy 短信登录弹层（R180） ----------
// 表单在面板里，而不是网关机上的 127.0.0.1 引导页：面板本来就可达（局域网/远程/手机网关都行），
// 而 127.0.0.1 在用户那台电脑上指向用户自己。msgid 全程只在服务端，前端不持有也不回传。
let loomySendTimer = null;

function openLoomyDialog() {
  $("loomyPhone").value = "";
  $("loomyCode").value = "";
  $("loomyMsg").textContent = "";
  $("btnLoomySend").disabled = false;
  $("btnLoomySend").textContent = "获取验证码";
  $("btnLoomySubmit").disabled = false;
  $("loomyOverlay").classList.remove("hidden");
  $("loomyPhone").focus();
}

function loomyDigits(el) { return (el.value || "").replace(/\D/g, ""); }

function loomySendCode() {
  const phone = loomyDigits($("loomyPhone"));
  if (phone.length !== 11) { $("loomyMsg").textContent = "请输入 11 位手机号"; return; }
  $("btnLoomySend").disabled = true;
  // 发码在途时锁住「登录」：否则用户抢在回包前提交，服务端还没有 msgid，
  // 会被误报成「没有下发记录」（引导页时代就踩过这个坑，R128）。
  $("btnLoomySubmit").disabled = true;
  $("loomyMsg").textContent = "正在发送验证码…";
  api("/api/login/loomy/send_code", { phone })
    .then((res) => {
      $("loomyMsg").textContent = res.message || "验证码已发送";
      $("loomyCode").focus();
      let left = 60;
      clearInterval(loomySendTimer);
      loomySendTimer = setInterval(() => {
        left -= 1;
        if (left <= 0) {
          clearInterval(loomySendTimer); loomySendTimer = null;
          $("btnLoomySend").disabled = false;
          $("btnLoomySend").textContent = "获取验证码";
          return;
        }
        $("btnLoomySend").textContent = `${left}s 后重发`;
      }, 1000);
    })
    .catch((e) => { $("loomyMsg").textContent = e.message || "验证码发送失败"; })
    .finally(() => { $("btnLoomySubmit").disabled = false; });
}

function loomySubmit() {
  const phone = loomyDigits($("loomyPhone"));
  const code = loomyDigits($("loomyCode"));
  if (phone.length !== 11) { $("loomyMsg").textContent = "请输入 11 位手机号"; return; }
  if (!code) { $("loomyMsg").textContent = "请输入短信验证码"; return; }
  $("btnLoomySubmit").disabled = true;
  $("loomyMsg").textContent = "正在登录…";
  // 「有没有发过验证码」不在前端判：服务端持有 msgid（含跨会话留存），前端也看不到它。
  api("/api/login/loomy/submit", { phone, code })
    .then((res) => {
      if (res.ok) {
        $("loomyMsg").textContent = res.message || "登录成功，正在保存账号…";
        return; // 收尾由 /api/state 的 login_busy 轮询统一做（它会把弹层关掉）
      }
      $("loomyMsg").textContent = res.message || "登录失败，请重试";
    })
    .catch((e) => { $("loomyMsg").textContent = e.message || "登录失败，请重试"; })
    .finally(() => { $("btnLoomySubmit").disabled = false; });
}

function bindLoomyDialog() {
  $("btnLoomySend").onclick = loomySendCode;
  $("btnLoomySubmit").onclick = loomySubmit;
  $("btnLoomyCancel").onclick = () => {
    $("loomyOverlay").classList.add("hidden");
    // 取消要通知后端收尾（否则会话与 4 分钟计时器白留着，卡片会一直显示「登录中」）。
    api("/api/login/cancel", {}).catch(() => {});
    stopLoginPoll();
  };
}

// 登录轮询
let loginPoll = null;
function startLoginPoll() {
  stopLoginPoll();
  loginPoll = setInterval(async () => {
    try {
      const st = await api("/api/state");
      if (!st.login_busy) {
        stopLoginPoll();
        $("loginOverlay").classList.add("hidden");
        // Loomy 的短信弹层同样要收尾（它不依赖 loginOverlay）。
        $("loomyOverlay").classList.add("hidden");
        // 后端在 login_error 里回传终态失败（超时/回调不可用/兑换失败）；
        // 拿不到就是真的成功了。
        if (st.login_error) {
          toast(st.login_error, 8000);
          return;
        }
        toast("登录完成，正在同步账号…");
        await loadState();
        refreshFees();
      }
    } catch (e) { /* 忽略 */ }
  }, 3000);
}
function stopLoginPoll() {
  if (loginPoll) { clearInterval(loginPoll); loginPoll = null; }
}

// ---------- 智谱清言登录（自动捕获 Cookie，手工粘贴为兜底） ----------
// 自动路径：wild-work 拉起独立 profile 的浏览器 → 用户正常登录 → CDP 捕获 Cookie。
// 独立 profile 天然隔离，多账号逐个添加互不干扰（无需手动开无痕）。
let glmPoll = null;

function startGLMLogin() {
  $("glmErr").textContent = "";
  $("glmStatus").textContent = "正在启动浏览器…";
  $("glmManual").classList.add("hidden");
  $("glmAuto").classList.remove("hidden");
  $("glmOverlay").classList.remove("hidden");
  api("/api/login/glm_auto", {})
    .then(() => {
      $("glmStatus").textContent = "浏览器已打开，请在其中登录智谱清言…";
      startGLMPoll();
    })
    .catch((e) => {
      $("glmStatus").textContent = "";
      $("glmErr").textContent = (e.message || "启动失败") + "（可展开下方手工方式）";
      $("glmManual").classList.remove("hidden");
    });
}

function startGLMPoll() {
  stopGLMPoll();
  glmPoll = setInterval(async () => {
    try {
      const st = await api("/api/login/glm_auto_status");
      if (st.status === "success") {
        stopGLMPoll();
        $("glmStatus").textContent = `✅ 已添加账号：${st.nickname || st.uid}`;
        toast("智谱清言账号已添加");
        await loadState();
        refreshFees();
        setTimeout(() => $("glmOverlay").classList.add("hidden"), 1200);
      } else if (st.status === "failed") {
        stopGLMPoll();
        $("glmStatus").textContent = "";
        $("glmErr").textContent = (st.error || "登录失败") + "（可展开下方手工方式）";
        $("glmManual").classList.remove("hidden");
      } else if (st.status === "cancelled" || st.status === "idle") {
        stopGLMPoll();
      }
    } catch (e) { /* 忽略瞬时错误 */ }
  }, 2000);
}

function stopGLMPoll() {
  if (glmPoll) { clearInterval(glmPoll); glmPoll = null; }
}

function cancelGLMLogin() {
  stopGLMPoll();
  api("/api/login/glm_auto_cancel", {}).catch(() => {});
  $("glmOverlay").classList.add("hidden");
}

// ---------- WPS Comate 登录（自动捕获 Cookie，手工粘贴为兜底） ----------
// 扫码登录：二维码由**服务端**向 qr.wps.cn 申请，面板就地显示；手机 WPS 扫码确认后，
// 服务端自己用 authcode 换 session Cookie 并落盘。全程不需要桌面/浏览器。
//
// 这是对「CDP 拉浏览器」方案的环境无关替换：CDP 只能拉起运行 wild-work 那台机器的
// 浏览器（NAS 无桌面就永远弹不出来），而用户自己浏览器里的 wps_sid 受同源策略保护读不到。
let comatePoll = null;

// 打开 Comate 添加弹层：直接申请二维码（少点一次按钮）。
// ---------- 豆包：扫码登录 ----------

function openDoubaoDialog() {
  $("doubaoErr").textContent = "";
  $("doubaoCookieErr").textContent = "";
  $("doubaoCookieInput").value = "";
  $("doubaoManual").classList.add("hidden");
  $("btnDoubaoManualToggle").textContent = "展开手工方式";
  $("doubaoQrImg").classList.add("hidden");
  $("doubaoQrEmpty").classList.remove("hidden");
  $("doubaoQrStatus").textContent = "正在申请二维码…";
  $("doubaoOverlay").classList.remove("hidden");
  startDoubaoQr();
}

function closeDoubaoDialog() {
  stopDoubaoPoll();
  $("doubaoOverlay").classList.add("hidden");
  // 没有进行中的会话时后端会回 400，属正常情况，静默即可。
  api("/api/login/doubao_qr_cancel", {}).catch(() => {});
}

// startDoubaoQr 申请（或重新申请）一张二维码并开始轮询扫码状态。
function startDoubaoQr() {
  stopDoubaoPoll();
  $("doubaoErr").textContent = "";
  $("doubaoQrStatus").textContent = "正在申请二维码…";
  $("doubaoQrImg").classList.add("hidden");
  $("doubaoQrEmpty").classList.remove("hidden");
  api("/api/login/doubao_qr", {})
    .then((st) => { renderDoubaoQr(st); startDoubaoPoll(); })
    .catch((e) => {
      $("doubaoQrStatus").textContent = "";
      $("doubaoQrEmpty").textContent = "二维码申请失败";
      $("doubaoErr").textContent = (e.message || "申请二维码失败") + "（可用下方手工粘贴 Cookie）";
      $("doubaoManual").classList.remove("hidden");
    });
}

// renderDoubaoQr 把后端状态画到弹层上（二维码图片、扫码进度）。
function renderDoubaoQr(st) {
  if (!st) return;
  if (st.qr) {
    const img = $("doubaoQrImg");
    // 上游每次换新二维码都是一个新地址，直接按值比较判断是否要重载。
    if (img.getAttribute("src") !== st.qr) img.setAttribute("src", st.qr);
    img.classList.remove("hidden");
    $("doubaoQrEmpty").classList.add("hidden");
  }
  if (st.state === "scanned") {
    $("doubaoQrStatus").textContent = st.hint || "已扫码，请在手机上确认登录";
  } else if (st.state === "pending") {
    $("doubaoQrStatus").textContent = "用手机豆包 App「扫一扫」扫描二维码";
  }
}

let doubaoPoll = null;

function startDoubaoPoll() {
  stopDoubaoPoll();
  doubaoPoll = setInterval(async () => {
    try {
      const st = await api("/api/login/doubao_qr_status");
      renderDoubaoQr(st);
      if (st.state === "success") {
        stopDoubaoPoll();
        $("doubaoQrStatus").textContent = `✅ 已添加账号：${st.uid}`;
        toast("豆包账号已添加");
        await loadState();
        refreshFees();
        setTimeout(() => closeDoubaoDialog(), 1200);
      } else if (st.state === "failed") {
        stopDoubaoPoll();
        $("doubaoQrStatus").textContent = "";
        $("doubaoErr").textContent = (st.error || "登录失败") + "（可用下方手工粘贴 Cookie）";
        $("doubaoManual").classList.remove("hidden");
      } else if (st.state === "cancelled" || st.state === "idle") {
        stopDoubaoPoll();
      }
    } catch (e) { /* 忽略瞬时错误 */ }
  }, 1500);
}

function stopDoubaoPoll() {
  if (doubaoPoll) { clearInterval(doubaoPoll); doubaoPoll = null; }
}

// submitDoubaoCookie 手工粘贴 Cookie：与扫码共用后端的同一条校验/落盘通道。
async function submitDoubaoCookie() {
  const raw = $("doubaoCookieInput").value || "";
  $("doubaoCookieErr").textContent = "";
  try {
    const r = await api("/api/login/doubao_cookie", { cookie: raw });
    if (r && r.warning) toast(r.warning);
    toast("豆包账号已添加");
    await loadState();
    refreshFees();
    closeDoubaoDialog();
  } catch (e) {
    $("doubaoCookieErr").textContent = e.message || "验证失败";
  }
}

function openComateDialog() {
  $("comateErr").textContent = "";
  $("comateManual").classList.add("hidden");
  $("comateSidInput").value = "";
  $("comateQrImg").classList.add("hidden");
  $("comateQrEmpty").classList.remove("hidden");
  $("comateQrStatus").textContent = "正在申请二维码…";
  $("comateOverlay").classList.remove("hidden");
  loadComateBrowserInfo();
  startComateQr();
}

// loadComateBrowserInfo 问后端「本机浏览器登录」这条路是否可用。
// 没配 login.comate_browser_cdp ⇒ 整块隐藏（配都不配就摆按钮，点了只会报错）；
// 配了但端口不通 ⇒ 仍显示，但把原因写在 hint 里（最常见是浏览器没带
// --remote-debugging-port 启动，静默隐藏会让人以为功能不存在）。
async function loadComateBrowserInfo() {
  const box = $("comateBrowser");
  box.classList.add("hidden");
  try {
    const info = await api("/api/login/comate_browser_info");
    if (!info || !info.configured) return;
    box.classList.remove("hidden");
    $("comateBrowserHint").textContent = info.available
      ? `已连接到本机浏览器（${info.endpoint}）`
      : `未连接到 ${info.endpoint}：${info.hint || "浏览器没有开启调试端口"}`;
    $("btnComateBrowserStart").disabled = !info.available;
  } catch (e) { /* 探测失败按未配置处理 */ }
}

// startComateBrowser 接管本机浏览器：后端开标签页到 WPS 登录页，这里轮询 Cookie 结果。
function startComateBrowser() {
  stopComatePoll();
  $("comateErr").textContent = "";
  $("comateBrowserStatus").textContent = "正在连接浏览器并打开登录页…";
  api("/api/login/comate_browser", {})
    .then((st) => {
      renderComateBrowser(st);
      startComatePoll("/api/login/comate_browser_status");
    })
    .catch((e) => {
      $("comateBrowserStatus").textContent = "";
      $("comateErr").textContent = (e.message || "连接浏览器失败") + "（可展开下方手工方式）";
      $("comateManual").classList.remove("hidden");
    });
}

function renderComateBrowser(st) {
  if (!st) return;
  if (st.state === "success") {
    $("comateBrowserStatus").textContent = `✅ 已添加账号：${st.nickname || st.uid}`;
  } else {
    $("comateBrowserStatus").textContent = st.hint || "请在浏览器里完成登录…";
  }
}

// startComateQr 申请（或重新申请）一张二维码并开始轮询扫码状态。
function startComateQr() {
  stopComatePoll();
  $("comateErr").textContent = "";
  $("comateQrStatus").textContent = "正在申请二维码…";
  $("comateQrImg").classList.add("hidden");
  $("comateQrEmpty").classList.remove("hidden");
  api("/api/login/comate_qr", {})
    .then((st) => {
      renderComateQr(st);
      startComatePoll();
    })
    .catch((e) => {
      // 申请不到二维码（网络不通/上游变更）→ 直接把人引到手工方式
      $("comateQrStatus").textContent = "";
      $("comateQrEmpty").textContent = "二维码申请失败";
      $("comateErr").textContent = (e.message || "申请二维码失败") + "（可展开下方手工方式）";
      $("comateManual").classList.remove("hidden");
    });
}

// renderComateQr 把后端状态画到弹层上（二维码图片、扫码进度）。
function renderComateQr(st) {
  if (!st) return;
  if (st.qr) {
    const img = $("comateQrImg");
    // 上游每次换新二维码都是一个新地址，直接按值比较即可判断是否要重载。
    if (img.getAttribute("src") !== st.qr) img.setAttribute("src", st.qr);
    img.classList.remove("hidden");
    $("comateQrEmpty").classList.add("hidden");
  }
  if (st.state === "scanned") {
    $("comateQrStatus").textContent = st.hint || "已扫码，请在手机 WPS 上确认登录";
  } else if (st.state === "pending") {
    $("comateQrStatus").textContent = "用手机 WPS Office「扫一扫」扫描二维码";
  }
}

let comatePollPath = "/api/login/comate_qr_status";

function startComatePoll(path) {
  stopComatePoll();
  comatePollPath = path || "/api/login/comate_qr_status";
  comatePoll = setInterval(async () => {
    try {
      const st = await api(comatePollPath);
      if (comatePollPath === "/api/login/comate_qr_status") renderComateQr(st);
      else renderComateBrowser(st);
      if (st.state === "success") {
        stopComatePoll();
        if (comatePollPath === "/api/login/comate_qr_status") {
          $("comateQrStatus").textContent = `✅ 已添加账号：${st.nickname || st.uid}`;
        } else {
          $("comateBrowserStatus").textContent = `✅ 已添加账号：${st.nickname || st.uid}`;
        }
        // toast 是单槽位（后一条覆盖前一条），故告警与成功文案合并成一条：
        // 同账号告警更重要（用户可能白加了），放前面。
        toast(st.warning ? `${st.warning} —— ${st.nickname || st.uid} 已添加` : "WPS Comate 账号已添加");
        await loadState();
        refreshFees();
        setTimeout(() => $("comateOverlay").classList.add("hidden"), 1200);
      } else if (st.state === "failed") {
        stopComatePoll();
        $("comateQrStatus").textContent = "";
        $("comateBrowserStatus").textContent = "";
        $("comateErr").textContent = (st.error || "登录失败") + "（可展开下方手工方式）";
        $("comateManual").classList.remove("hidden");
      } else if (st.state === "cancelled" || st.state === "idle") {
        stopComatePoll();
      }
    } catch (e) { /* 忽略瞬时错误 */ }
  }, 1500);
}

function stopComatePoll() {
  if (comatePoll) { clearInterval(comatePoll); comatePoll = null; }
}

function cancelComateLogin() {
  stopComatePoll();
  // 没有进行中的会话时后端会回 400，属正常情况，静默即可。
  api("/api/login/comate_qr_cancel", {}).catch(() => {});
  api("/api/login/comate_browser_cancel", {}).catch(() => {});
  $("comateOverlay").classList.add("hidden");
}

// ---- 小浣熊「接管本机浏览器」登录（StartRaccoonBrowserLogin 的前端）----
// startLoginPoll 的 loginOverlay 不能展示这类流程的结果（后端不走 /api/login/start
// 编排），所以独立一个小轮询；成功/失败都走 toast + 关闭登录弹窗。
let raccoonBrowserPoll = null;

function startRaccoonBrowser() {
  stopLoginPoll();
  $("loginMsg").textContent = "正在连接你的浏览器并打开小浣熊登录页…（请在弹出的标签页里登录，完成后本工具会自动添加账号）";
  $("loginOverlay").classList.remove("hidden");
  api("/api/login/raccoon_browser", {})
    .then(() => {
      stopRaccoonBrowserPoll();
      raccoonBrowserPoll = setInterval(async () => {
        try {
          const st = await api("/api/login/raccoon_browser_status");
          if (st.state === "success") {
            stopRaccoonBrowserPoll();
            $("loginOverlay").classList.add("hidden");
            toast(`✅ 小浣熊账号已添加：${st.nickname || st.uid}`);
            loadState();
          } else if (st.state === "failed" || st.state === "cancelled") {
            stopRaccoonBrowserPoll();
            $("loginMsg").textContent = `❌ 登录未完成：${st.error || st.state}`;
          }
        } catch (e) { /* 瞬时网络错误下轮继续 */ }
      }, 2000);
    })
    .catch((e) => {
      $("loginMsg").textContent = `❌ 连接浏览器失败：${e.message || e}`
        + "（请确认浏览器以 --remote-debugging-port 启动，且 login.comate_browser_cdp 配置正确）";
    });
}

function stopRaccoonBrowserPoll() {
  if (raccoonBrowserPoll) { clearInterval(raccoonBrowserPoll); raccoonBrowserPoll = null; }
}

// startRaccoonLoginEntry 小浣熊登录统一入口（startLogin 顶部与
// promptLogin 的主按钮最终都汇到这里）。CDP 可用 ⇒ 接管浏览器；否则 ⇒ 链接粘贴。
async function startRaccoonLoginEntry() {
  try {
    const info = await api("/api/login/comate_browser_info");
    if (info && info.configured && info.available) {
      startRaccoonBrowser();
      return;
    }
  } catch (e) { /* 探测失败走链接路径 */ }
  await startRaccoonLinkLogin();
}

// ---- 小浣熊「授权链接 + 粘贴回调」登录（A2A 同协议）----
// startRaccoonLinkLogin 生成一次性授权链接，展示给用户复制 → 到任意浏览器实例
// 打开并登录 → 把地址栏里 office-raccoon:// 开头的整条 URL 粘回来提交。
// 复用通用登录弹层的 lcCallbackRow（与 LobsterAI/CodeArts 的手动回调同构）。
async function startRaccoonLinkLogin() {
  try {
    const r = await api("/api/login/raccoon_link", {});
    if (!r.url) { toast("无法生成登录链接"); return; }
    $("loginTitle").textContent = "添加 小浣熊 账号（授权链接）";
    $("loginMsg").innerHTML =
      `1. 点「复制链接」，把授权页地址粘贴到<b>任意浏览器实例</b>（新开窗口 / 无痕窗 / 独立 profile 均可）打开并登录。<br>`
      + `2. 登录成功后浏览器会跳到一条 <code>office-raccoon://</code> 开头的地址（打不开是正常的，地址栏里有它即可）。<br>`
      + `3. 复制地址栏里的<b>整条 URL</b> 粘到下方提交，本工具会自动换取凭据并添加账号。<br>`
      + `<div class="hint" style="margin-top:8px">每个浏览器实例只保留一个小浣熊登录态：换新实例登录新账号，不会挤掉已登录账号。</div>`;
    $("loginOverlay").classList.remove("hidden");
    $("btnCopyUrl").dataset.url = r.url;
    $("lcCallbackHint").textContent =
      "提交物二选一：① 登录后地址栏停在 office-raccoon://auth/callback?code=… 上（未装客户端时）⇒ 整条复制；"
      + "② 已装官方客户端的机器会被客户端拦截跳转（页面显示\u201c授权成功，请返回客户端\u201d）⇒ 在该浏览器按 F12 → Application → Cookies → xiaohuanxiong.com，"
      + "找到 xhx_token，复制它的值粘到上面提交（效果等价）。";
    $("lcCallbackUrl").value = "";
    $("lcCallbackRow").classList.remove("hidden");
  } catch (e) {
    toast(e.message);
  }
}

// openRaccoonOnboarding 小浣熊新手任务弹层：查询任务状态 + 逐条领取。
function openRaccoonOnboarding(uid) {
  // 复用确认弹层改造成信息弹层：直接用通用 modal 太重，这里用 confirm + 逐条领取的
  // 轻量交互（任务只有两条，面板价值集中在「一键全领」上）。
  api("/api/raccoon/onboarding?uid=" + encodeURIComponent(uid))  // 无 body ⇒ GET；按 uid 分桶查台账
    .then(async (st) => {
      const uidShort = uid.length > 18 ? uid.slice(0, 14) + "…" : uid;
      const tasks = (st.tasks || []).map((t) =>
        `${t.done ? "✅" : "⬜"} ${t.title}（${t.points} 分）`
      ).join("\n");
      const undone = (st.tasks || []).filter((t) => !t.done);
      if (!undone.length) {
        toast("小浣熊新手任务已全部领取（或无可显示的任务）");
        return;
      }
      const msg = `账号 ${uidShort}\n${tasks}\n\n领取未完成的 ${undone.length} 条？`;
      if (!confirm(msg)) return;
      let got = 0, failed = 0;
      for (const t of undone) {
        try {
          const r = await api("/api/raccoon/onboarding_claim", { uid, task_key: t.key });
          got += r.points || 0;
          toast(`「${t.title}」：${r.granted ? `领取成功 +${r.points} 分` : "上游早已发放过（granted=false，已登记为已领取）"}`);
        } catch (e) {
          failed++;
          toast(`「${t.title}」领取失败：${e.message}`, 8000);
        }
      }
      if (got > 0) toast(`新手任务共入账 ${got} 分`);
      if (failed) toast(`${failed} 条领取失败，可稍后重试（幂等，不会重复加分）`, 8000);
      await loadState();
    })
    .catch((e) => toast(e.message));
}

// submitRaccoonCallback 提交粘贴的回调地址（raccoon 专用端点，state 校验+兑换+落盘
// 都在这一次调用里完成，不走 /api/login/callback 的渠道分派）。
async function submitRaccoonCallback() {
  const url = ($("lcCallbackUrl").value || "").trim();
  if (!url) { toast("请先粘贴 office-raccoon:// 开头的完整 URL"); return; }
  try {
    const r = await api("/api/login/raccoon_callback", { callback: url });
    $("lcCallbackUrl").value = "";
    $("lcCallbackRow").classList.add("hidden");
    $("loginOverlay").classList.add("hidden");
    toast(`✅ 小浣熊账号已添加：${r.uid || ""}`);
    await loadState();
    refreshFees();
  } catch (e) {
    $("lcCallbackHint").textContent = "提交失败：" + e.message;
  }
}

// openTeleAgentDialog 打开 TeleAgent 的 X-Token 粘贴层（浏览器登录的兜底入口）。
function openTeleAgentDialog() {
  $("teleAgentTokenInput").value = "";
  $("teleAgentErr").textContent = "";
  $("teleAgentOverlay").classList.remove("hidden");
  setTimeout(() => $("teleAgentTokenInput").focus(), 30);
}

// submitTeleAgentToken 提交官方桌面端的 X-Token（浏览器登录的兜底入口）。
// 后端先解 JWT 取身份、再调一次只读用户中心探针（零积分消耗），通过后才落盘。
// token 与官方桌面端共用：导入前请关闭桌面端，否则它启动/每 6 小时的自动刷新
// 会轮换 token 并把本工具这份顶成失效。
async function submitTeleAgentToken() {
  const token = ($("teleAgentTokenInput").value || "").trim();
  if (!token) { $("teleAgentErr").textContent = "请粘贴 X-Token"; return; }
  if (token.split(".").length !== 3) {
    $("teleAgentErr").textContent = "X-Token 应为三段式 JWT（形如 xxx.yyy.zzz）";
    return;
  }
  const btn = $("btnTeleAgentSubmit");
  btn.disabled = true;
  $("teleAgentErr").textContent = "验证中…";
  try {
    await api("/api/login/teleagent_token", { token });
    $("teleAgentOverlay").classList.add("hidden");
    $("teleAgentTokenInput").value = "";
    toast("TeleAgent 账号已添加");
    await loadState();
    refreshFees();
  } catch (e) {
    $("teleAgentErr").textContent = e.message || "验证失败";
  } finally {
    btn.disabled = false;
  }
}

// submitClineKey 提交用户粘贴的 Cline 官方 API Key。
// 后端只做「GET /api/v1/api-keys 验证 + 落盘」，零 token 消耗；
// 返回的 warning 非空表示「这把 Key 与已有账号同属一个 Cline 账号」——
// 官方配额按账号计（…UsageCostUSDPerUser），同账号多 Key 不会扩额度，必须显式告知。
async function submitClineKey() {
  const key = ($("clineKeyInput").value || "").trim();
  if (!key) { $("clineErr").textContent = "请粘贴 API Key（sk_ 开头）"; return; }
  const btn = $("btnClineSubmit");
  btn.disabled = true;
  $("clineErr").textContent = "验证中…";
  try {
    const r = await api("/api/login/cline_key", { api_key: key });
    $("clineOverlay").classList.add("hidden");
    $("clineKeyInput").value = "";
    if (r && r.warning) toast(r.warning);
    toast("Cline 账号已添加");
    await loadState();
    refreshFees();
  } catch (e) {
    $("clineErr").textContent = e.message || "验证失败";
  } finally {
    btn.disabled = false;
  }
}

// submitComateSID 提交用户粘贴的 wps_sid Cookie。
// 后端只做「GET /models 验证 + 落盘」，零积分消耗；
// 返回的 warning 非空表示「这份 wps_sid 与已有账号相同」——
// 积分按 WPS 账号计，同账号重复粘贴不扩额度，必须显式告知。
async function submitComateSID() {
  const sid = ($("comateSidInput").value || "").trim();
  if (!sid) { $("comateErr").textContent = "请粘贴 wps_sid Cookie"; return; }
  const btn = $("btnComateSubmit");
  btn.disabled = true;
  $("comateErr").textContent = "验证中…";
  try {
    const r = await api("/api/login/comate_sid", { sid });
    $("comateOverlay").classList.add("hidden");
    $("comateSidInput").value = "";
    if (r && r.warning) toast(r.warning);
    toast("WPS Comate 账号已添加");
    await loadState();
    refreshFees();
  } catch (e) {
    $("comateErr").textContent = e.message || "验证失败";
  } finally {
    btn.disabled = false;
  }
}

// submitLingxiSID 提交用户粘贴的 wps_sid Cookie（灵犀渠道）。
// 后端只做「GET plans 验证 + 落盘」，零智点消耗，且能在验证阶段发现
// 「灵犀侧未开通」（UserUnauthorized）；warning 语义同 comate（同账号不扩智点）。
async function submitLingxiSID() {
  const sid = ($("lingxiSidInput").value || "").trim();
  if (!sid) { $("lingxiErr").textContent = "请粘贴 wps_sid Cookie"; return; }
  const btn = $("btnLingxiSubmit");
  btn.disabled = true;
  $("lingxiErr").textContent = "验证中…";
  try {
    const r = await api("/api/login/lingxi_sid", { sid });
    $("lingxiOverlay").classList.add("hidden");
    $("lingxiSidInput").value = "";
    if (r && r.warning) toast(r.warning);
    toast("WPS 灵犀账号已添加");
    await loadState();
    refreshFees();
  } catch (e) {
    $("lingxiErr").textContent = e.message || "验证失败";
  } finally {
    btn.disabled = false;
  }
}

// ---------- ModelScope 两区：粘贴 ms- Access Token（无 CDP / 无扫码） ----------
// 为什么两区共用一个弹层：凭据形态完全相同（`ms-` token）、只有区域与提交端点不同；
// 复制两份弹层只会多一处漏改点。渠道存储在模块变量 msPendingKind 里，不往 DOM 里塞 hidden input
// （弹层里只该有一个输入框：token）。
let msPendingKind = "modelscope";
function openMsDialog(channel) {
  msPendingKind = channel === "modelscopeai" ? "modelscopeai" : "modelscope";
  const label = chLabel(msPendingKind);
  $("msTitle").textContent = "添加 " + label + " 账号";
  $("msRegion").innerHTML = msPendingKind === "modelscopeai"
    ? "当前渠道：ModelScopeAI（国际站 api-inference.modelscope.ai）—— 请粘贴<b>国际站</b>账号生成的 token。"
    : "当前渠道：ModelScope（国内站 api-inference.modelscope.cn）—— 请粘贴<b>国内站</b>账号生成的 token。";
  $("msTokenInput").value = "";
  $("msErr").textContent = "";
  $("msOverlay").classList.remove("hidden");
  setTimeout(() => $("msTokenInput").focus(), 30);
}
// closeMsDialog 关闭即清空输入：token 是凭据，不得留在 DOM 里。
function closeMsDialog() {
  $("msTokenInput").value = "";
  $("msErr").textContent = "";
  $("msOverlay").classList.add("hidden");
}
// submitMsToken 提交粘贴的 Access Token。
// 后端只做「GET /v1/models 验证 + 落盘」（零 token 消耗）；错误原文透传，
// 内嵌「区域不通用 / 绑阿里云实名 / 重新生成」三条自查项（见 modelscope.ValidateToken）。
async function submitMsToken() {
  const token = ($("msTokenInput").value || "").trim();
  if (!token) { $("msErr").textContent = "请粘贴 ms- 开头的 Access Token"; return; }
  const kind = msPendingKind;
  const path = kind === "modelscopeai" ? "/api/login/modelscopeai_token" : "/api/login/modelscope_token";
  const btn = $("btnMsSubmit");
  btn.disabled = true;
  $("msErr").textContent = "验证中…";
  try {
    const r = await api(path, { token });
    closeMsDialog();
    if (r && r.warning) toast(r.warning);
    toast(chLabel(kind) + " 账号已添加");
    await loadState();
    refreshFees();
  } catch (e) {
    // 错误位留在弹层里（不要 close）：整段文案就是「下一步该做什么」
    $("msErr").textContent = e.message || "验证失败";
  } finally {
    btn.disabled = false;
  }
}

// ---------- ChatGPT Web：粘贴网页会话的两段凭据 ----------
// 为什么是**两个**输入框：凭据是整组网页会话（Cookie 族 + Authorization），只贴一段会得到
// 「校验也过、每次请求都 403」的账号（本渠道最难排障的失败形态）。没有扫码/CDP 入口：
// CDP 只能拉起**网关那台机器**上的浏览器，对远程 dashboard + 无人值守网关无用（R104）。
function openChatGPTPasteDialog() {
  $("chatgptTitle").textContent = "添加 " + chLabel("chatgpt") + " 账号";
  $("cgptCookieInput").value = "";
  $("cgptAuthInput").value = "";
  $("cgptErr").textContent = "";
  $("cgptImportResult").textContent = "";
  $("chatgptOverlay").classList.remove("hidden");
  setTimeout(() => $("cgptCookieInput").focus(), 30);
}
// closeChatGPTPasteDialog 关闭即清空两个输入：它们都是凭据，不得留在 DOM 里。
function closeChatGPTPasteDialog() {
  $("cgptCookieInput").value = "";
  $("cgptAuthInput").value = "";
  $("cgptErr").textContent = "";
  $("cgptImportResult").textContent = "";
  $("chatgptOverlay").classList.add("hidden");
}
// submitChatGPTAuth 提交两段凭据：后端先打一次零配额 /backend-api/me 校验，
// 通过才落盘并让账号立刻出现在账号页（前端只需 loadState）。
async function submitChatGPTAuth() {
  const cookie = ($("cgptCookieInput").value || "").trim();
  const authorization = ($("cgptAuthInput").value || "").trim();
  // 本地先点名缺哪一段（不打上游）：后端的同类报错也这么写，但少一次往返。
  if (!cookie) { $("cgptErr").textContent = "请粘贴 Cookie 头（整段）"; return; }
  if (!authorization) { $("cgptErr").textContent = "请粘贴 Authorization 头（Bearer eyJ…）"; return; }
  const btn = $("btnCgptSubmit");
  btn.disabled = true;
  $("cgptErr").textContent = "验证中…";
  try {
    const r = await api("/api/login/chatgpt_auth", { cookie, authorization });
    // 成功：**先清空输入框**再关弹层（凭据不得留在 DOM 里）
    $("cgptCookieInput").value = "";
    $("cgptAuthInput").value = "";
    closeChatGPTPasteDialog();
    if (r && r.warning) toast(r.warning, 8000);
    toast(chLabel("chatgpt") + " 账号已添加");
    await loadState();
    refreshFees();
  } catch (e) {
    // 失败：错误留在弹层里（不关、不清），用户只需改其中一段
    $("cgptErr").textContent = e.message || "验证失败";
  } finally {
    btn.disabled = false;
  }
}

// ---------- DeepAI Code：粘贴桌面端 API Key ----------
// 凭据是一枚不轮换的 API Key（无 refresh 端点）：失效只能重新登录桌面端再粘一枚。
// 校验是**零费用**的目录请求（对话花 Theos、/theos 推进签到环，都不能当校验用）。
function openDeepAIDialog() {
  $("deepaiTitle").textContent = "添加 " + chLabel("deepai") + " 账号";
  $("deepaiKeyInput").value = "";
  $("deepaiCallbackInput").value = "";
  $("deepaiErr").style.color = "var(--danger)";
  $("deepaiErr").textContent = "";
  $("deepaiOverlay").classList.remove("hidden");
  setTimeout(() => $("deepaiKeyInput").focus(), 30);
}
// closeDeepAIDialog 关闭即清空输入：它是凭据，不得留在 DOM 里。
// 方式一：浏览器登录（复用通用登录弹层：window.open 授权页 + 3s 轮询 + 粘贴回调行）。
// 为什么不在这里自己轮询：通用那套已经把「login_busy 归零 / login_error 终态 /
// 无痕窗口不能 window.open」这些坑踩平了，再来一份必然漂移。
// deepaiProxy 弹层里那条共用「出口（可选）」输入（四条方式都吃它）。
function deepaiProxy() {
  const el = $("deepaiProxyInput");
  return el ? (el.value || "").trim() : "";
}

async function startDeepAIBrowserLogin() {
  $("deepaiErr").textContent = "";
  const proxy = deepaiProxy();
  closeDeepAIDialog();
  await startLogin("deepai", "", proxy);
}

// 方式二：粘贴回调地址（浏览器与网关不同机时）。与通用弹层里的「提交」同一个端点、
// 同一套错误语义（state 不匹配 / 只粘了 code 都会被拒，且流程不终止）。
async function submitDeepAICallback() {
  const url = ($("deepaiCallbackInput").value || "").trim();
  if (!url) { $("deepaiErr").textContent = "请先粘贴浏览器地址栏里的完整链接"; return; }
  $("deepaiErr").style.color = "var(--muted)";
  $("deepaiErr").textContent = "提交中…";
  try {
    await api("/api/login/callback", { url });
    $("deepaiCallbackInput").value = "";
    closeDeepAIDialog();
    toast("已提交回调地址，正在换取凭据…");
    startLoginPoll();
  } catch (e) {
    $("deepaiErr").style.color = "var(--danger)";
    $("deepaiErr").textContent = e.message || "提交失败";
  }
}

// 方式四：从本机桌面端凭据导入（与粘贴 Key 同一条落盘通道）。
async function importDeepAIDesktop() {
  $("deepaiErr").style.color = "var(--danger)";
  $("deepaiErr").textContent = "读取中…";
  try {
    const r = await api("/api/login/deepai_import", { proxy: deepaiProxy() });
    $("deepaiErr").textContent = "";
    toast(chLabel("deepai") + " 账号已导入" + (r.warning ? "：" + r.warning : ""));
    closeDeepAIDialog();
    await loadState();
    refreshFees();
  } catch (e) {
    $("deepaiErr").style.color = "var(--danger)";
    $("deepaiErr").textContent = e.message || "导入失败";
  }
}

function closeDeepAIDialog() {
  $("deepaiKeyInput").value = "";
  $("deepaiCallbackInput").value = "";
  if ($("deepaiProxyInput")) $("deepaiProxyInput").value = "";
  $("deepaiErr").textContent = "";
  $("deepaiOverlay").classList.add("hidden");
}
async function submitDeepAIKey() {
  const key = ($("deepaiKeyInput").value || "").trim();
  if (!key) { $("deepaiErr").textContent = "请粘贴桌面端 API Key"; return; }
  const btn = $("btnDeepAIKeySubmit");
  btn.disabled = true;
  $("deepaiErr").textContent = "验证中…";
  try {
    const r = await api("/api/login/deepai_key", { api_key: key, proxy: deepaiProxy() });
    $("deepaiKeyInput").value = "";
    closeDeepAIDialog();
    if (r && r.warning) toast(r.warning, 8000);
    toast(chLabel("deepai") + " 账号已添加");
    await loadState();
    refreshFees();
  } catch (e) {
    // 失败：错误留在弹层里（不关、不清），用户只需换一枚 Key。
    $("deepaiErr").textContent = e.message || "验证失败";
  } finally {
    btn.disabled = false;
  }
}

// importChatGPTFromDir 从 ww3 客户端数据目录批量导入存量凭据（票 08）。
// 后端逐个文件解析（复用同一份解析器）→ 一次零费用 /backend-api/me 校验 → 不覆盖已存在账号，
// 并把**每个文件**的结果回传（file / 短 uid / status / reason），前端逐条展示。
// 路径层错误（目录不存在、目录里没有凭据文件）走 cgptErr —— 用户要能看出「路径不对」。
async function importChatGPTFromDir() {
  const dir = ($("cgptImportDir").value || "").trim();
  if (!dir) { $("cgptErr").textContent = "请填写 ww3 客户端的数据目录（含 auths/ 子目录）"; return; }
  const btn = $("btnCgptImport");
  btn.disabled = true;
  $("cgptErr").textContent = "";
  $("cgptImportResult").textContent = "扫描并逐个校验中…";
  try {
    const r = await api("/api/account/import_local", { channel: "chatgpt", dir });
    const items = r.accounts || [];
    const LABEL = { imported: "已导入", duplicate: "已存在，已跳过", invalid: "文件无效", failed: "校验失败" };
    $("cgptImportResult").innerHTML = items.map((it) =>
      `<div><code>${esc(it.file)}</code>`
      + (it.uid ? ` · <code>${esc(it.uid)}</code>` : "")
      + ` · ${esc(LABEL[it.status] || it.status)}`
      + (it.reason ? ` —— ${esc(it.reason)}` : "") + `</div>`).join("");
    if (r.note) toast(`${chLabel("chatgpt")}：${r.note}`, 8000);
    else toast(`已导入 ${r.imported || 0} 个 ${chLabel("chatgpt")} 账号`);
    if (r.imported > 0) { $("cgptImportDir").value = ""; await loadState(); refreshFees(); }
  } catch (e) {
    // 路径不对：留在弹层里、不清结果，用户改路径再试
    $("cgptImportResult").textContent = "";
    $("cgptErr").textContent = e.message || "导入失败";
  } finally {
    btn.disabled = false;
  }
}

// 手工兜底：粘贴 refresh_token
async function submitGLMToken() {
  const token = ($("glmTokenInput").value || "").trim();
  if (!token) { $("glmErr").textContent = "请粘贴 refresh_token"; return; }
  const btn = $("btnGLMSubmit");
  btn.disabled = true;
  $("glmErr").textContent = "验证中…";
  try {
    await api("/api/login/glm_token", { refresh_token: token });
    stopGLMPoll();
    $("glmOverlay").classList.add("hidden");
    toast("智谱清言账号已添加");
    await loadState();
    refreshFees();
  } catch (e) {
    $("glmErr").textContent = e.message || "验证失败";
  } finally {
    btn.disabled = false;
  }
}

// ---------- 签到时间（设置弹层内编辑；单次变更立即保存） ----------
function delTime(t) {
  const times = (state.checkin_times || []).filter((x) => x !== t);
  saveTimes(times);
}

function addTime() {
  // 点「＋」不再**直接**塞入当前时刻（旧行为：想加 21:30 只能先加「现在」再删，
  // 用户 2026-10-21 报「签到时间添加没法手动选」）。改为就地展开一个原生
  // <input type="time">，选好再点「确定」；取消 / Esc / 点别处即收起，且不发请求。
  const box = $("timeEditor");
  if (!box.hidden) { closeTimeEditor(); return; }
  const now = new Date();
  $("timePicker").value = `${String(now.getHours()).padStart(2, "0")}:${String(now.getMinutes()).padStart(2, "0")}`;
  box.hidden = false;
  $("timePicker").focus();
}

function closeTimeEditor() {
  $("timeEditor").hidden = true;
}

function commitTime() {
  const v = ($("timePicker").value || "").trim();
  if (!v) { toast("请先选择时间"); return; }
  const times = (state.checkin_times || []).slice();
  if (times.includes(v)) { toast(`${v} 已在列表中`); closeTimeEditor(); return; }
  times.push(v);
  closeTimeEditor();
  saveTimes(times.sort());
}

async function saveTimes(times) {
  try {
    await api("/api/config/checkin_times", { times });
    toast("签到时间已更新");
    loadState();
  } catch (e) { toast(e.message); }
}

// ---------- 开机自启（设置弹层内，切换立即保存） ----------
// ---------- 请求体摘要（诊断开关，设置弹层内，切换立即保存） ----------
async function toggleBodyLog() {
  try {
    await api("/api/config/body_log", { on: $("chkBodyLog").checked });
    toast("设置已保存");
  } catch (e) { toast(e.message); loadState(); }
}

async function toggleAutostart() {
  try {
    await api("/api/config/autostart", { on: $("chkAutostart").checked });
    toast("设置已保存");
  } catch (e) { toast(e.message); loadState(); }
}

// ---------- 模型降级链（设置弹层：原模型无可用账号时按链顶备胎，不粘滞自动切回） ----------
// fbRules 编辑态副本（openSettings 时从 state.model_fallback 深拷贝；保存成功后由 loadState 刷新）
let fbRules = [];

// fbFromSet 汇总当前全部主力模型ID（跨规则）：**只喂「主力唯一」的候选隐藏**
// （新增规则的主力框 / 行内主力框），不再用于备胎排除——备胎允许是其他规则的主力。
// 每次下拉 render 实时取，主力列表变更即同步可选范围。
function fbFromSet() {
  const s = {};
  for (const r of fbRules) if (r.from) s[r.from] = true;
  return s;
}
// fbSelfLoop 是「备胎 = 本规则自己的主力」的唯一判据（自环）。
// 备胎侧全部 6 处排除（行内候选集 / 行内点选守卫 / 底栏候选集 / 新增规则预过滤 /
// ＋ 追加 / 回车追加）与 2 处清洗（渲染前 / 保存前）共用它，避免各写一份而漂移。
// 语义边界：同一模型可以既是某规则的主力、又作为**其他规则**的备胎（重叠合法）；
// 只有「备胎 = 本规则自己的主力」这种自环被禁止。
function fbSelfLoop(from, model) {
  return String(model || "").trim() === String(from || "").trim();
}
// fbSelfExclude 把 self-loop 判据包成「候选排除集」形式（attachModelPicker 的 excludeSet API 要集合）。
function fbSelfExclude(from) {
  const s = {};
  const t = String(from || "").trim();
  if (t) s[t] = true;
  return s;
}
// fbAppendTo 把解析后的备胎追加到第 i 条规则（跳过自环与已上链项），返回实际追加条数。
function fbAppendTo(i, tos) {
  const r = fbRules[i];
  if (!r) return 0;
  const before = r.to.length;
  r.to.push(...tos.filter((t) => !fbSelfLoop(r.from, t) && !r.to.includes(t)));
  return r.to.length - before;
}
// fbSanitize 就地清洗 fbRules：只剔除「本规则自环」（备胎 = 该条规则自己的主力），返回剔除条数。
// **其他规则的主力不是脏数据**：历史版本按「全部主力集合」清洗，打开面板时会把合法的重叠
// 条目静默删掉（还顺带亮「未保存」）；现收窄为只剔自环。renderFbList 每轮渲染前先过一遍
// （所有编辑路径都经 renderFbList 重渲染，chip 索引始终与清洗后数组一致），保存前再兜底一次。
function fbSanitize() {
  let dropped = 0;
  for (const r of fbRules) {
    const keep = r.to.filter((t) => !fbSelfLoop(r.from, t));
    dropped += r.to.length - keep.length;
    r.to = keep;
  }
  return dropped;
}

// updateFbDirty / updateEffDirty：编辑态与服务端态比对，有差异时亮「未保存」提示。
// 比对基于 JSON 序列化（fbRules/to 顺序敏感——改序也算未保存，语义正确）；保存成功
// 后服务端态刷新（loadState → openSettings 未重开时由 save 回调手动清），零差异即隐藏。
function fbServerRules() { return JSON.stringify(state.model_fallback || []); }
function updateFbDirty() {
  const el = $("fbDirty");
  if (!el) return;
  el.style.display = JSON.stringify(fbRules) === fbServerRules() ? "none" : "";
}
function updateEffDirty() {
  const el = $("effDirty");
  if (!el) return;
  const effs = state.reasoning_efforts || {};
  const g = $("effGlobalInput").value.trim();
  const cur = {}; if (g) cur["*"] = g;
  for (const r of effRules) cur[r.model] = r.effort;
  const norm = (o) => JSON.stringify(Object.keys(o).sort().map((k) => [k, o[k]]));
  el.style.display = norm(cur) === norm(effs) ? "none" : "";
}

// renderFbList 渲染降级链编辑区：每条规则一个卡片区块（自定义渠道卡片同款设计语言）——
// head 行 = 「规则 N」徽标 + 主力模型ID 输入框 + 🗑；body = 备胎链 chips（含序号与拖拽）+ 添加行。
// chip 序号即降级优先级（内核 pickModelFallback 按 rule.To 顺序取第一个可承载备胎），
// 拖动改序只改编辑态 fbRules，点「保存降级链」才落盘（语义与上游一致）。
// 交互全部事件委托在 #fbList 上（data-del-rule / data-del-to / data-add-to / data-edit-idx /
// dragstart / dragover / drop / dragend），每轮 innerHTML 重建后委托仍然有效。
function renderFbList() {
  const dropped = fbSanitize(); // 自环校验：备胎不得等于本规则自己的主力（chip 索引与数据一致）
  if (dropped > 0) toast(`已自动剔除 ${dropped} 个自环备胎（备胎不能等于本规则的主力）`); // 唯一剔除时机：打开面板首轮（历史脏数据）/ 改主力波及本行
  const rows = fbRules.map((r, i) => {
    const tos = r.to.map((t, j) =>
      `<span class="fb-to-chip" draggable="true" data-chip="${i}:${j}" data-model="${esc(t)}" title="${esc(t)}（拖动调整顺序，序号 = 降级优先级）">`
      + `<span class="chip-idx">${j + 1}</span><span class="chip-grip">⠿</span>${esc(t)}`
      + `<a data-del-to="${i}:${j}" title="移除该备胎">×</a></span>`
    ).join("");
    return `<div class="fb-rule-card">
      <div class="fb-rule-head">
        <span class="fb-rule-badge">规则 ${i + 1}</span>
        <input class="input fb-name-edit" data-name-idx="${i}" value="${esc(r.name || "")}" spellcheck="false" maxlength="64" title="别名（可选）：主力模型的另一个名字，客户端请求它等同于请求主力模型。大小写敏感，不能含 / 、空白、逗号、*" placeholder="别名（可选，如 fast）">
        <span class="pk-wrap fb-from-wrap"><input class="input fb-from-edit" data-edit-idx="${i}" value="${esc(r.from)}" spellcheck="false" title="主力模型ID（channel/model，可编辑；失焦或回车确认，点「保存降级链」生效）" placeholder="主力模型ID（channel/model）"></span>
        <button class="icon-btn" data-del-rule="${i}" title="删除整条规则">🗑</button>
      </div>
      <div class="fb-rule-body">
        ${r.name ? `<div class="fb-alias-chip"><span class="fb-alias-txt">别名 <code>${esc(r.name)}</code> · 客户端可直接请求</span><button class="icon-btn fb-alias-copy" data-copy-alias="${i}" title="复制别名到剪贴板">复制</button></div>` : ""}
        <div class="fb-chips">${tos || `<span class="hint">（无备胎）</span>`}</div>
        <div class="row" style="margin-top:2px">
          <span class="pk-wrap grow"><input class="input fb-to-add" data-add-idx="${i}" spellcheck="false" placeholder="＋ 备胎模型ID（模糊搜索 / 回车添加 / 逗号分隔多个）"></span>
          <button class="icon-btn" data-add-to="${i}" title="把添加框中的备胎追加到该规则末尾">＋</button>
        </div>
      </div>
    </div>`;
  }).join("");
  $("fbList").innerHTML = rows || `<div class="fb-empty">暂无规则——原模型无可用账号时将直接返回 503 提示</div>`;
  $("fbErr").textContent = "";
  attachFbPickers();
  updateFbDirty();
  updateFbAliasWarn();
}

// parseModelList 解析备胎输入：逗号/空格/换行分隔多个 channel/model，本地形态校验。
function parseModelList(raw) {
  const out = [];
  for (const p of String(raw || "").split(/[,，\s]+/)) {
    const t = p.trim();
    if (!t) continue;
    if (!/^[^/]+\/.+/.test(t)) return [null, `备胎模型 ${t} 需为 channel/model 形式（如 workbuddyai/glm-5.2）`];
    out.push(t);
  }
  return [out, ""];
}

// attachFbPickers 给 renderFbList 产出的行内输入框挂模糊搜索下拉（每轮 innerHTML 重建后重挂）：
// - 主力模型ID（.fb-from-edit）：单选下拉，选中回填；Enter 无候选时 blur 确认（原行为）。
// - 行内备胎添加框（.fb-to-add）：多选下拉——点选即追加到备胎链末尾（精确等值去重，
//   与上游 to.includes 全等语义一致）、已上链模型从候选隐藏、可连续选择多个。
function attachFbPickers() {
  for (const inp of $("fbList").querySelectorAll(".fb-from-edit")) {
    const self = fbRules[+inp.dataset.editIdx].from; // 自身当前值保留可见，仅排除其他规则主力（重复由 change 唯一性校验兜底）
    attachModelPicker(inp, { excludeSet: () => { const s = { ...fbFromSet() }; delete s[self]; return s; } });
  }
  for (const inp of $("fbList").querySelectorAll(".fb-to-add")) {
    const i = +inp.dataset.addIdx;
    attachModelPicker(inp, {
      stayOpen: true,
      // 只排本规则自己的主力 + 已上链项：其他规则的主力必须留在候选里（重叠合法）
      excludeSet: () => { const s = fbSelfExclude(fbRules[i] && fbRules[i].from); for (const t of (fbRules[i] && fbRules[i].to) || []) s[t] = true; return s; },
      onPick: (id) => {
        const r = fbRules[i];
        if (!r) return;
        if (fbAppendTo(i, [id]) === 0) return; // 自环或已上链 → 不追加（候选已隐藏，双保险）
        renderFbList();
        toast(`已加入备胎链第 ${r.to.length} 位（点保存生效）`);
      },
    });
  }
}

// fbAliasValidate 别名即时校验（前端只为即时反馈，后端 SetModelFallback 才是唯一真相）。
// 返回 [硬错误文案, 软警告文案]：硬错误阻止保存；软警告（与真实模型裸名重合）只提示。
// 规则与后端同源（config.ValidAliasName）：不含 / 、空白、逗号、*；大小写敏感。
function fbAliasValidate() {
  const names = {};
  const mapKeys = Object.keys((state.compat && state.compat.model_map) || {});
  const channels = new Set(((state.compat && state.compat.channels) || []).concat(Array.from(RESERVED_CHANNEL_NAMES)));
  const bareNames = new Set(collectAllModels().map((x) => x.short));
  const warns = [];
  for (let i = 0; i < fbRules.length; i++) {
    const nm = String(fbRules[i].name || "").trim();
    if (!nm) continue;
    const where = `规则 ${i + 1} 的别名 ${nm}`;
    if (nm.includes("/")) return [`${where} 不能含 /（别名是裸名，不是 channel/model 形式）`, ""];
    if (/[\s,*，　]/.test(nm)) return [`${where} 不能含空白、逗号或 *`, ""];
    if (names[nm]) return [`${where} 与${names[nm]}重名（别名不可重复，大小写敏感：Fast ≠ fast）`, ""];
    names[nm] = `规则 ${i + 1} `;
    if (mapKeys.includes(nm)) return [`${where} 与 compat.model_map 的键重名（别名优先，但同名会造出「有时走映射、有时走别名」的幽灵行为）`, ""];
    if (channels.has(nm)) return [`${where} 与渠道名重名（会搅乱前缀解析）`, ""];
    if (bareNames.has(nm)) warns.push(`别名 ${nm} 与某个真实模型的裸名重合：运行时按别名走（别名优先于 model_map / default_channel）`);
  }
  return ["", warns.join("；")];
}

// updateFbAliasWarn 把软警告渲染到黄字提示行（不阻止保存）。
function updateFbAliasWarn() {
  const el = $("fbAliasWarn");
  if (!el) return;
  const [, warn] = fbAliasValidate();
  el.textContent = warn ? "⚠ " + warn : "";
  el.style.display = warn ? "" : "none";
}

async function saveModelFallback() {
  try {
    fbSanitize(); // 落盘前自环兜底（正常路径 renderFbList 已清洗过，防御未来路径）
    const [hardErr] = fbAliasValidate();
    if (hardErr) { $("fbErr").textContent = hardErr; return; } // 前端即时反馈（后端仍独立判定）
    const resp = await api("/api/config/model_fallback", { rules: fbRules });
    // 后端软警告（如别名与真实裸名重合）如实透出，不阻止保存
    const warns = (resp && resp.warnings) || [];
    toast(warns.length ? "降级链已保存（热生效），有 " + warns.length + " 条提示" : "降级链已保存（热生效）");
    if (warns.length) $("fbAliasWarn").textContent = "⚠ " + warns.join("；");
    if (warns.length) $("fbAliasWarn").style.display = "";
    $("fbErr").textContent = "";
    state.model_fallback = JSON.parse(JSON.stringify(fbRules)); // 即时同步服务端态基准，提示随之熄灭
    updateFbDirty();
    loadState();
  } catch (e) { $("fbErr").textContent = e.message; }
}

// ---------- 自定义渠道（OpenAI 兼容，R66） ----------
// RESERVED_CHANNEL_NAMES 与 provider.BuiltinKinds() 同集（+ ModelNamespaces 的上游命名空间）：
// 与内建渠道同名时 server/app 两层会指向不同 Runtime，故前端先给即时反馈（后端同样会拒）。
// ⚠️ 新增内建渠道时这里要同步：漏一个就变成「前端不拦、保存后才报错」
//   （ui-static-check 会对比 provider.go 的 Kind 常量）。
const RESERVED_CHANNEL_NAMES = new Set([
  "workbuddy", "workbuddyai", "traework", "traecode", "qoder", "qodercn", "qodercom",
  "qwenwork", "monkeycode", "raccoon", "loomy", "oczen", "kilo", "minimax", "lobsterai",
  "zcode", "gemini", "codearts", "deepai", "glm", "cline", "officeace", "comate", "lingxi",
  "modelscope", "modelscopeai",
  "doubao", // 豆包（扫码/Cookie 渠道）
  "chatgpt", // ChatGPT 网页逆向通道
  "teleagent", // TeleAgent（中国电信 TeleAI）
  "cline-free", // ModelNamespaces：上游 ID 自带命名空间，自定义渠道不得占用
]);
let editCustomChannels = [];

// parseTokens 解析带 k/M 单位的 token 数（如 1M→1000000、64k→64000）；纯数字原样返回。
function parseTokens(str, fallback) {
  if (str === undefined || str === null || str === "") return fallback || 0;
  if (typeof str === "number") return str;
  const s = String(str).trim();
  if (!s) return fallback || 0;
  const upper = s.toUpperCase();
  let mult = 1;
  let numStr = upper;
  if (upper.endsWith("M")) {
    mult = 1000000;
    numStr = upper.slice(0, -1).trim();
  } else if (upper.endsWith("K")) {
    mult = 1000;
    numStr = upper.slice(0, -1).trim();
  }
  const n = parseFloat(numStr);
  if (isNaN(n) || n < 0) return fallback || 0;
  return Math.round(n * mult);
}

// formatTokenCount 反向格式化：优先整数 k/M（1M、64k），非整除时保留一位小数。
function formatTokenCount(num) {
  if (!num) return "—";
  if (num >= 1000000 && num % 100000 === 0) return `${num / 1000000}M`;
  if (num >= 1000 && num % 1000 === 0) return `${num / 1000}k`;
  if (num >= 1000000) return `${(num / 1000000).toFixed(1).replace(/\.0$/, "")}M`;
  if (num >= 1000) return `${(num / 1000).toFixed(1).replace(/\.0$/, "")}k`;
  return String(num);
}

// capSourceTag 能力来源小章（R119）：「上游」= /models 声明过，「手填」= 用户在面板填的，
// 「未探测」= 从来没拉过 / 拉了但上游什么能力字段都没给。
// 为什么要显示：旧版导入把「1M/64k/全能力」当上游声明写死，面板与 /v1/models
// 把「不知道」冒充成「上游说的」（R49 同款纪律）；来源标出来后用户才知道该去补哪些。
// 措辞与费率页 capText() 共用同一套语义，不在两处另维护名单。
function capSourceTag(src) {
  const s = src || "unknown";
  const map = { api: ["上游", "cap-api", "能力/上下文来自上游 /models 声明"], user: ["手填", "cap-user", "能力/上下文由您在面板手填（本工具不核实）"], unknown: ["未探测", "cap-unknown", "未拿到能力信息：点「＋ 模型」拉一次上游 /models；不编造默认值"] };
  const [txt, cls, tip] = map[s] || map.unknown;
  return `<span class="cm-meta ${cls}" title="${esc(tip)}">${txt}</span>`;
}

function renderCustomChList() {
  // R85：每个 Provider 一个区块，Provider 自己一行（信息 + 操作），
  // 它下面的每个模型也各占一行（模型信息 + 操作）。**任何一行都不换行**，
  // 靠横向滚动兜底而不是折行。
  const blocks = editCustomChannels.map((c, i) => {
    const keyMask = c.api_key || "无密钥"; // 后端已脱敏（maskKey），前端再切一遍会把脱敏串切坏（R121）
    const models = c.models || [];

    const modelRows = models.map((m, j) => {
      const mid = typeof m === "string" ? m : m.id;
      const ctxNum = typeof m === "object" ? parseTokens(m.context_window, 0) : 0;
      const outNum = typeof m === "object" ? parseTokens(m.max_tokens, 0) : 0;
      const ctx = ctxNum ? formatTokenCount(ctxNum) : "—";
      const out = outNum ? formatTokenCount(outNum) : "—";
      const efforts = typeof m === "object" && m.reasoning_efforts ? m.reasoning_efforts : [];
      const caps = [];
      if (typeof m === "object" && m.supports_images) caps.push("识图");
      if (typeof m === "object" && (m.supports_reasoning || efforts.length)) caps.push("思考");
      if (typeof m !== "object" || m.supports_tools !== false) caps.push("工具");
      // 未探测过能力的行不得把「工具」当成已声明显示（上面那个兼容分支在旧数据上永远为真）
      const srcTag = capSourceTag(typeof m === "object" ? m.cap_source : "");
      return `<div class="cm-model-row">
        <div class="cm-info">
          <code class="cm-model-id" title="${esc(mid)}">${esc(mid)}</code>
          ${srcTag}
          <span class="cm-meta">上下文 ${esc(ctx)}</span>
          <span class="cm-meta">输出 ${esc(out)}</span>
          <span class="cm-meta ${efforts.length ? "cm-effort" : ""}">${efforts.length ? "档位 " + esc(efforts.join("/")) : "无思考"}</span>
          <span class="cm-meta">${esc(caps.join("·") || "—")}</span>
        </div>
        <button class="btn small cm-btn-edit" data-edit-model-in="${i}:${j}">编辑</button>
        <button class="btn small danger cm-btn-del" data-del-model-in="${i}:${j}">删除</button>
      </div>`;
    }).join("");

    return `<div class="cm-provider">
      <div class="cm-provider-row">
        <div class="cm-info">
          ${chBadge(c.name, editCustomChannels)}
          <span class="cm-url" title="${esc(c.base_url)}">${esc(c.base_url)}</span>
          <span class="cm-key hint" data-ch-name="${esc(c.name)}" style="cursor:pointer"
            title="点击复制完整 api-key（此时才向后端取明文）">[${esc(keyMask)}]</span>
          <span class="cm-meta">${models.length} 个模型</span>
        </div>
        <button class="btn small cm-btn-edit" data-edit-custom="${i}">编辑</button>
        <button class="btn small cm-btn-add" data-add-model-in="${i}" title="打开模型面板：默认是上游 /models 清单（点 ＋ 加入），第二个页签手填/编辑">＋ 模型</button>
        <button class="btn small danger cm-btn-del" data-del-custom="${i}">删除</button>
      </div>
      <div class="cm-models">
        ${modelRows || '<div class="cm-model-row cm-empty-row"><span class="hint" style="margin:0">（该 Provider 还没有模型，点「＋ 模型」）</span></div>'}
      </div>
    </div>`;
  }).join("");

  $("customChList").innerHTML = blocks || `<div class="hint">（暂无自定义 Provider，点下方「＋ 新增 Provider」开始配置）</div>`;
  $("customChErr").textContent = "";
  $("customChOk").textContent = "";
}



// ---------- 思考强度注入（设置弹层：客户端未传 reasoning_effort 时按模型注入档位） ----------
// effRules 编辑态副本（openSettings 时从 state.reasoning_efforts 拷贝，`*` 全局默认
// 单独走「全局默认」输入行；保存成功后由 loadState 刷新）。
let effRules = [];

// renderEffList 渲染模型档位编辑区：每条映射一个卡片区块（降级链规则卡片同款设计语言）——
// 「映射 N」徽标 + 模型 ID（超长省略，title 悬浮看全）→ 档位 + 🗑；左对齐不撑满整行。
function renderEffList() {
  const rows = effRules.map((r, i) =>
    `<div class="fb-rule-card fb-map-card">
      <div class="fb-rule-head">
        <span class="fb-rule-badge">映射 ${i + 1}</span>
        <span class="fb-map-model" title="${esc(r.model)}">${esc(r.model)}</span>
        <span class="fb-map-arrow">→</span>
        <span class="fb-map-eff">${esc(r.effort)}</span>
        <button class="icon-btn" data-del-eff="${i}" title="删除该映射">🗑</button>
      </div>
    </div>`
  ).join("");
  $("effList").innerHTML = rows || `<div class="fb-empty">暂无模型档位——未配置的请求不注入</div>`;
  $("effErr").textContent = "";
  updateEffDirty();
}

async function saveReasoningEfforts() {
  try {
    const efforts = {};
    const g = $("effGlobalInput").value.trim();
    if (g) efforts["*"] = g;
    for (const r of effRules) efforts[r.model] = r.effort;
    await api("/api/config/reasoning_efforts", { efforts });
    toast("思考强度已保存（热生效）");
    $("effErr").textContent = "";
    state.reasoning_efforts = efforts; // 即时同步服务端态基准，提示随之熄灭
    updateEffDirty();
    loadState();
  } catch (e) { $("effErr").textContent = e.message; }
}

// ---------- 设置弹层（统一配置：监听/API-Key/签到/自启/模型路由/备用上游通道） ----------
// renderBackupProxy 回显全局备用上游通道（单一地址，空 = 关闭）。
// 定位是**备份链路**而不是全局代理：不参与常规请求，仅渠道命中「上游地区拒绝」
// 时在同一次请求内自动取用（决议 R57），故文案里不说「走代理」而说「重发」。
function renderBackupProxy() {
  const inp = $("backupProxyInput");
  inp.value = state.backup_proxy || "";
  inp.placeholder = "如 socks5://127.0.0.1:1080 或 http://127.0.0.1:7890（留空 = 关闭）";
  // 生效位：后端同时回 backup_proxy（配置）与 backup_proxy_active（运行时已装载）。
  // 两者不等 = 配置写了但进程内未生效（地址不合法/启动失败），必须让用户看见。
  const s = $("backupProxyState");
  s.textContent = !state.backup_proxy ? ""
    : (state.backup_proxy_active ? "● 已生效" : "未生效（地址无效或启动失败）");
  s.style.color = state.backup_proxy && !state.backup_proxy_active ? "var(--danger)" : (state.backup_proxy_active ? "var(--ok)" : "var(--muted)");
  $("proxyErr").textContent = "";
}

// selectedHost 当前下拉框（+自定义输入）选定的监听主机名。
// 与后端 config.Listen 归一化口径保持一致：空/`::` 等通配写法按「全部网卡」看待（即对外暴露）。
function selectedHost() {
  const v = $("selHost").value;
  if (v !== "__custom__") return v;
  return $("inHost").value.trim();
}

// isLoopbackHost 判定是否「仅本机可访问」：环回 IP / localhost。
// 对应后端 config.Listen.IsLoopback：**显式写环回才算安全**，空主机名视为对外暴露。
function isLoopbackHost(h) {
  const s = (h || "").trim().toLowerCase().replace(/^\[|\]$/g, "");
  if (s === "localhost") return true;
  return s === "127.0.0.1" || s === "::1" || /^127\./.test(s);
}

// syncListenRisk 按当前选定的监听地址，动态显示/隐藏黄色警告条与管理密码的必填星号。
// 默认 127.0.0.1（本机）时两者均不显示——本机监听无需密码，提示只会干扰。
function syncListenRisk() {
  const needPass = !isLoopbackHost(selectedHost());
  $("listenRiskTip").classList.toggle("hidden", !needPass);
  $("adminPassReq").classList.toggle("hidden", !needPass);
}

function openSettings() {
  // 弹层互斥：打开设置时收起「查找模型」（#134）
  $("modelSearchOverlay").classList.add("hidden");
  // 监听
  $("inPort").value = state.listen_port;
  $("selHost").value = state.listen_host === "127.0.0.1" ? "127.0.0.1"
    : (state.listen_host === "0.0.0.0" || state.listen_host === "" || state.listen_host === "::") ? "0.0.0.0"
    : "__custom__";
  if ($("selHost").value === "__custom__") {
    $("inHost").value = state.listen_host;
    $("customHostRow").classList.remove("hidden");
  } else {
    $("customHostRow").classList.add("hidden");
  }
  // API-Key
  $("keyInput").value = state.api_key;
  // 管理密码：后端不回显，只提示是否已设置（留空 = 不改动，与 oczen key 同一「未改动」约定）
  $("adminPassInput").value = "";
  $("adminPassInput").placeholder = state.admin_pass_set
    ? "已设置（留空 = 不改动；填入新值 = 修改）"
    : (state.auth_required ? "必填：监听非 127.0.0.1 时面板必须鉴权" : "留空 = 面板不鉴权（仅本机监听时允许）");
  // 模型路由
  const cc = state.compat || {};
  const channels = cc.channels || [];
  $("selCh").innerHTML = channels.map(c => `<option value="${c}">${c}</option>`).join("");
  $("selCh").value = cc.default_channel || (channels[0] || "");
  $("inMaxTok").value = cc.max_tokens_cap || 0;
  const map = cc.model_map || {};
  const entries = Object.entries(map);
  $("mapSummary").textContent = entries.length === 0 ? "（空）" : entries.map(([k,v]) => `${k} → ${v}`).join("\u00A0 \u00A0");
  // 映射编辑器：随对话框打开而重置为当前值，收起
  $("mapText").value = entries.map(([k,v]) => `${k} = ${v}`).join("\n");
  $("mapEditor").classList.add("hidden");
  $("mapErr").textContent = "";
  renderMapPresets(channels);
  // 备用上游通道 + oczen 自定义 key
  renderBackupProxy();
  $("oczenKeyInput").value = state.oczen_api_key || ""; // 回显脱敏值；未改动则原样回传，后端按脱敏值识别为「未变」
  $("oczenKeyInput").dataset.touched = "";
  // 模型降级链
  if (!lastFees) loadFees();
  fbRules = JSON.parse(JSON.stringify(state.model_fallback || []));
  renderFbList();
  $("fbFromInput").value = ""; $("fbToInput").value = "";
  // 思考强度注入（`*` 全局默认单独回显到「全局默认」行）
  const effs = state.reasoning_efforts || {};
  effRules = Object.entries(effs).filter(([k]) => k !== "*").map(([model, effort]) => ({ model, effort }));
  $("effGlobalInput").value = effs["*"] || "";
  renderEffList();
  $("effModelInput").value = ""; $("effEffortInput").value = "";
  // 自动签到 + 开机自启
  $("chkAutostart").checked = !!state.autostart;
  // 临期口径（1/2/7）：后端唯一真源；旧后端不读该字段时回退默认 1 日
  setExpiringDays(state.expiring_days);
  $("selExpiring").value = String(EXPIRING_DAYS);
  $("chkLoopGuard").checked = state.loop_guard !== false; // 缺省（旧后端）按开启显示
  $("chkRepairToolPairing").checked = state.repair_tool_pairing !== false; // 同上：旧后端不读该字段时按开启显示（与服务端默认值一致）
  $("chkBodyLog").checked = !!state.body_log;
  syncListenRisk(); // 按当前监听地址初始化警告条与必填星号
  $("settingsOverlay").classList.remove("hidden");
}

function closeSettings() {
  closeTimeEditor(); // 弹层关掉时不留半开的时间选择器
  $("settingsOverlay").classList.add("hidden");
  closeModelSearch();
}

// ---------- 渠道编辑弹窗（R82） ----------
// 主列表只做一行展示，新增/修改渠道都走这个弹窗。
// editChIdx = -1 表示新增；>=0 表示修改 editCustomChannels[editChIdx]。
// ceKeyPlain 只活在这个弹窗开关闭期间（R122 眼睛）：明文不回写列表/配置对象，
// 配置里永远只存用户填的或后端下发的脱敏串，关窗即清。
let editChIdx = -1;
let ceKeyPlain = "";

function openChannelEditor(idx) {
  editChIdx = typeof idx === "number" ? idx : -1;
  const ch = editChIdx >= 0 ? editCustomChannels[editChIdx] : null;
  $("channelEditorTitle").textContent = ch ? "编辑渠道" : "新增渠道";
  $("ceName").value = ch ? ch.name : "";
  // R122：放开渠道标识可改（旧版直接 disabled）。改名等于换路由，代价在保存时
  // 弹确认告知，并由后端级联 config 引用 / 隔离旧 state 快照。
  $("ceName").disabled = false;
  $("ceURL").value = ch ? ch.base_url : "";
  $("ceKey").value = ch ? (ch.api_key || "") : "";
  $("ceKey").type = "password"; // 明文不默认展开，眼睛点一下才取
  ceKeyPlain = "";
  $("ceErr").textContent = "";
  setCeHint("");
  $("channelEditorOverlay").classList.remove("hidden");
  setTimeout(() => (ch ? $("ceURL") : $("ceName")).focus(), 50);
}

function closeChannelEditor() {
  $("channelEditorOverlay").classList.add("hidden");
  editChIdx = -1;
  // 明文不得留在 DOM 里等下一次开窗被误提交（R122）。
  $("ceKey").value = "";
  $("ceKey").type = "password";
  ceKeyPlain = "";
}

// toggleCeKeyEye API Key 旁的眼睛（R122：编辑态也能看明文，与「点复制取原文」同一口径）。
// 新增态框里就是用户刚打的字，直接切 type、**不发请求**；
// 编辑态框里是后端下发的脱敏串，只能那一下按需取回明文。
async function toggleCeKeyEye() {
  const inp = $("ceKey");
  if (inp.type === "text") { inp.type = "password"; setCeHint(""); return; }
  const name = editChIdx >= 0 ? (editCustomChannels[editChIdx] || {}).name : "";
  if (!isMaskedKey(inp.value)) {           // 没配 key / 刚填的明文：就地显示
    inp.type = "text";
    setCeHint("");
    return;
  }
  if (!name) return setCeHint("请先填渠道标识并保存后再取明文", true);
  if (ceKeyPlain) { inp.value = ceKeyPlain; inp.type = "text"; return; }
  setCeHint("正在取回明文…", false);
  try {
    const res = await api("/api/config/custom_channel_key", { name });
    if (!res.ok || !res.api_key) { setCeHint("该渠道未配置 api-key", true); return; }
    ceKeyPlain = res.api_key;
    inp.value = ceKeyPlain;
    inp.type = "text";
    setCeHint("已显示明文（只有这一条，不随列表下发）", false);
  } catch (e) {
    setCeHint("取明文失败：" + e.message, true);
  }
}

// stripQuotes 去掉首尾成对引号/反引号：从 markdown 代码块或 curl 示例里粘地址常见。
function stripQuotes(s) {
  s = (s || "").trim();
  const q = `'"\``;
  if (s.length > 1 && q.includes(s[0]) && s[s.length - 1] === s[0]) return s.slice(1, -1).trim();
  return s;
}

// isMaskedKey 认后端下发的脱敏形态（**** / … / ••）。它不是用户真填的密钥，
// 提交时要原样送回，后端按渠道名找回真实值（与 Go 侧 isMaskedKey 同一口径，两边得同步改）。
const isMaskedKey = (k) => !!k && (k.includes("****") || k.includes("…") || k.includes("••"));

// looksLikeEndpoint 放宽录入：允许漏协议头（后端按内/外网补 http/https）、允许带 /chat/completions
// 尾巴（后端会剥）。只拦真正的误粘：含空白、或连 host 形状都不是。
function looksLikeEndpoint(u) {
  if (/\s/.test(u)) return false;
  if (/^https?:\/\//i.test(u)) return true;
  return /^[a-z0-9.\-]+(:\d+)?(\/|$)/i.test(u);
}

function setCeHint(msg, bad) {
  const el = $("ceHint");
  if (!el) return;
  el.textContent = msg || "";
  el.style.color = bad ? "var(--danger)" : "var(--muted)";
}

// probeCustomChannel 发一次探测：后端做规范化 + 候选根嗅探 + 能力解析（R121）。
// 脱敏态的 api_key 原样发出，由后端 resolveCustomKey 按渠道名换成真值。
function probeCustomChannel(ch) {
  return api("/api/config/custom_channel_test", { name: ch.name, base_url: ch.base_url, api_key: ch.api_key });
}

// applyProbeResult 把探测结论落回 target.base_url，并写一行可行动的结论。
// 失败时必须把试过的地址逐条列出来：只说「连接失败」用户无从知道是 key 错还是路径错。
function applyProbeResult(res, target, setHint) {
  if (!res) return;
  if (res.base_url) target.base_url = res.base_url;
  const bits = [res.models_ok ? `模型目录 ${(res.models || []).length} 个` : "模型目录不可用",
    res.chat_ok ? "对话端点存在" : "对话端点未确认"];
  const tail = res.note ? `；${res.note}` : "";
  if (res.ok) {
    setHint(`✓ ${target.base_url} ｜ ${bits.join(" ｜ ")}${tail}`, false);
  } else {
    const tried = (res.tries || []).map((t) => `${t.url} → ${t.status || t.err || "?"}`).join("； ");
    setHint(`✗ ${res.error || "没能确认端点"}（${bits.join(" ｜ ")}）${tail}${tried ? ` ｜ 试过：${tried}` : ""}`, true);
  }
}

// sniffInto 探测并把确认后的根写回 target（调用方负责把 target.base_url 同步回表单/列表）。
async function sniffInto(target, setHint) {
  if (!target.base_url) {
    setHint("请先填 Base URL", true);
    return null;
  }
  setHint("正在规范化并向上游确认端点…", false);
  try {
    const res = await probeCustomChannel(target);
    applyProbeResult(res, target, setHint);
    return res;
  } catch (e) {
    setHint("识别失败：" + e.message, true);
    return null;
  }
}

// sniffFromEditor 渠道编辑器里的「🔍 识别端点」：把确认后的根回填进输入框（所见即所存）。
async function sniffFromEditor() {
  const t = { name: $("ceName").value.trim().toLowerCase(), base_url: stripQuotes($("ceURL").value), api_key: $("ceKey").value.trim() };
  const res = await sniffInto(t, setCeHint);
  if (res && t.base_url) $("ceURL").value = t.base_url;
  return res;
}

function saveChannelEditor() {
  const name = $("ceName").value.trim().toLowerCase();
  const url = stripQuotes($("ceURL").value);
  const key = ceKeyPlain || $("ceKey").value.trim(); // 眼睛取回的明文以它为准（R122）
  const fail = (m) => { $("ceErr").textContent = m; };
  if (!name) return fail("请填入渠道标识");
  if (!/^[a-zA-Z0-9_\-]+$/.test(name)) return fail("渠道标识仅允许字母、数字、下划线、短横线");
  if (RESERVED_CHANNEL_NAMES.has(name)) return fail(`渠道标识 ${name} 与内建渠道同名，请另取一个`);
  if (!url) return fail("请填入 Base URL");
  // 不再硬性要求 https:// 开头（R121）：本地 one-api 常常是 http://127.0.0.1:11434/v1，
  // 用户从文档里复制的又多是带尾巴的完整地址，交给后端规范化比在这里拦人更合适。
  if (!looksLikeEndpoint(url)) return fail("Base URL 不像合法地址（形如 api.example.com/v1 或 https://…）");
  if (editChIdx >= 0) {
    const ch = editCustomChannels[editChIdx];
    if (name !== ch.name && editCustomChannels.some((c) => c.name.toLowerCase() === name)) return fail(`已存在同名渠道 ${name}`);
    const changed = ch.base_url !== url || (ch.api_key || "") !== key;
    const renamed = name !== ch.name;
    // 改名要用户自己知情：历史流水留在旧名、旧前缀请求立即 400（本工具不做 alias）。
    if (renamed && !confirm(`把渠道标识 ${ch.name} 改为 ${name}？\n\n· 以 ${ch.name}/ 开头的模型 ID 需改成 ${name}/…（旧前缀会报 unknown channel）\n· 历史用量/积分流水仍记在 ${ch.name} 下，不会跟着改`)) return;
    if (renamed) pendingRenames.push({ new: name, old: ch.name });
    Object.assign(ch, { name, base_url: url, api_key: key });
    closeChannelEditor();
    renderCustomChList();
    $("customChOk").textContent = renamed ? `已改名为 ${name}，点「保存全部配置」生效` : "已更新，点击「保存全部配置」生效";
    $("customChErr").textContent = "";
    // 改动过接入点就顺手确认一次（异步，不拦保存）：确认到的根会就地回写。
    if (changed || renamed) sniffInto(ch, (m, bad) => { $("customChErr").textContent = bad ? m : ""; if (!bad) { $("customChOk").textContent = m; renderCustomChList(); } });
    return;
  }
  if (editCustomChannels.some((c) => c.name.toLowerCase() === name)) return fail(`已存在同名渠道 ${name}`);
  // enabled 字段后端已废弃（R83 移除「停用」概念），不再写这个死字段。
  const idx = editCustomChannels.length;
  editCustomChannels.push({ name, base_url: url, api_key: key, models: [] });
  closeChannelEditor();
  renderCustomChList();
  $("customChErr").textContent = "";
  // 需求②：Provider 一行一key 填完就自动拉一次 /models 并弹勾选列表，
  // 不让用户再「先保存→回列表→点导入」三跳。拉失败也不拦保存（只提一句）。
  $("customChOk").textContent = "已添加，正在规范化并确认端点、拉取模型列表…";
  openModelPick(idx, "api");
}

// ---------- 模型面板（R122：导入与手填合并成一个 tab panel） ----------
// 旧版是三个弹窗（模型管理 / 单模型编辑 / 导入勾选）。一个渠道的模型只有两个来路
// （上游列出来的 / 自己填的），分三个入口只会让用户来回找；列表也从「勾选 → 导入选中」
// 改成逐行 ＋/− 立即增删：勾完还是要点保存，中间那步没有意义。
let mgrChIdx = -1;      // 当前面板服务的渠道（editCustomChannels 下标）
let editModelIdx = -1;  // 手填页签正在编辑的模型下标（-1=新增）
let pickTab = "api";
let pendingRenames = [];
// upstreamModels 只存拉到的原始条目 {id, cap}；「是否已添加」渲染时现算，
// 不在这里夹 exists/checked 状态，否则增删后要同步两处必漂移。
let upstreamModels = [];

function openModelPick(idx, tab, modelIdx) {
  const ch = editCustomChannels[idx];
  if (!ch) return;
  mgrChIdx = idx;
  pickTab = tab === "manual" ? "manual" : "api";
  editModelIdx = typeof modelIdx === "number" ? modelIdx : -1;
  $("modelPickOverlay").classList.remove("hidden");
  if (pickTab === "manual") {
    // 从模型行「编辑」进来时只想改个能力，不该顺手打上游一发请求（手填页签自绘表单）
    openModelEditor(editModelIdx);
  } else {
    switchPickTab("api");
    loadUpstreamModels();
  }
}

// switchPickTab 切页签：只改可见性，不重拉上游（重新拉靠「↻」按钮）。
function switchPickTab(tab) {
  pickTab = tab === "manual" ? "manual" : "api";
  document.querySelectorAll("#modelPickOverlay [data-pick-tab]").forEach((b) => {
    b.classList.toggle("active", b.dataset.pickTab === pickTab);
  });
  $("pickPaneApi").classList.toggle("hidden", pickTab !== "api");
  $("pickPaneManual").classList.toggle("hidden", pickTab !== "manual");
  const ch = editCustomChannels[mgrChIdx];
  $("pickChName").textContent = ch ? `${ch.name}（已配置 ${(ch.models || []).length} 个）` : "";
  $("btnMeSave").textContent = editModelIdx >= 0 ? "保存此模型" : "添加此模型";
}

function closeModelPick() {
  $("modelPickOverlay").classList.add("hidden");
  $("meId").value = "";
  upstreamModels = [];
  mgrChIdx = -1;
  editModelIdx = -1;
}

// renderImportList 上游清单逐行：行尾一个 ＋/− 按钮（未添加＝＋，已添加＝－），
// 已添加的行另给「更新能力」（把旧版编造的默认值洗成上游真值）。
function renderImportList() {
  const ch = editCustomChannels[mgrChIdx];
  if (!ch) { $("importList").innerHTML = ""; return; }
  const have = new Set((ch.models || []).map((m) => (typeof m === "string" ? m : m.id)));
  const kw = $("importFilter").value.trim().toLowerCase();
  const rows = upstreamModels.map((m, i) => {
    if (kw && !m.id.toLowerCase().includes(kw)) return "";
    const on = have.has(m.id);
    const btn = on
      ? `<button class="btn small danger" data-pick-toggle="${i}" title="从本渠道移除该模型">－</button>` +
        `<button class="btn small cm-btn-cap" data-apply-cap="${i}"${m.cap ? "" : " disabled"} title="${m.cap ? "用本次拉到的上游能力覆写已存模型（不动模型 ID）" : "本次未拉到该模型的能力信息"}">更新能力</button>`
      : `<button class="btn small primary" data-pick-toggle="${i}" title="加入本渠道（写入配置仍需点「保存」）">＋</button>`;
    return `<div class="import-row${on ? " picked" : ""}"><label class="import-name"><code>${esc(m.id)}</code>${capSummaryHtml(m.cap)}</label>${btn}</div>`;
  }).join("");
  $("importList").innerHTML = rows || '<div class="hint">（没有匹配的模型）</div>';
  switchPickTab(pickTab); // 同步标题里的「已配置 N 个」与按钮文案
}

// togglePickModel 行尾 ＋/−：直接改编辑态（与删模型行一致，统一由「保存」落盘）。
function togglePickModel(i) {
  const ch = editCustomChannels[mgrChIdx];
  const row = upstreamModels[i];
  if (!ch || !row) return;
  ch.models = ch.models || [];
  const k = ch.models.findIndex((m) => (typeof m === "string" ? m : m.id) === row.id);
  if (k >= 0) {
    ch.models.splice(k, 1);
    $("customChOk").textContent = `已移除 ${row.id}，点「保存」生效`;
  } else {
    ch.models.push(row.cap ? capToModelConfig(row.cap) : { id: row.id });
    $("customChOk").textContent = `已添加 ${row.id}，点「保存」生效`;
  }
  renderCustomChList();
  renderImportList();
}

// loadUpstreamModels 拉一次该渠道的上游目录（后端已做规范化 + 候选根嗅探 + 能力解析）。
async function loadUpstreamModels() {
  const ch = editCustomChannels[mgrChIdx];
  if (!ch) return;
  upstreamModels = [];
  $("importHint").textContent = `从 ${ch.base_url} 的 /models 拉取…`;
  $("importErr").textContent = "";
  $("importList").innerHTML = '<div class="hint">加载中…</div>';
  try {
    const res = await probeCustomChannel(ch);
    // 确认过的根就地回写（R121）：用户粘的可能是漏协议头或带 /chat/completions 尾巴的地址。
    if (res.base_url && res.base_url !== ch.base_url) {
      ch.base_url = res.base_url;
      renderCustomChList();
    }
    $("importList").innerHTML = "";
    if (!res.ok) {
      const tried = (res.tries || []).map((t) => `${t.url} → ${t.status || t.err || "?"}`).join("； ");
      $("importErr").textContent = `拉取失败：${res.error || "上游未返回模型列表"}${tried ? `（试过：${tried}）` : ""}`;
      $("importHint").textContent = res.base_url ? `接入点 ${res.base_url}` : "";
      return;
    }
    const caps = res.caps && res.caps.length ? res.caps : null;
    const list = caps || (res.models || []).filter((id) => id).map((id) => ({ id }));
    upstreamModels = list.filter((c) => c && c.id).map((c) => ({ id: c.id, cap: caps ? c : null }));
    const noCap = upstreamModels.filter((m) => !m.cap).length;
    $("importHint").textContent = `接入点 ${ch.base_url}${res.chat_ok ? "（对话端点已确认）" : ""}｜上游共 ${upstreamModels.length} 个模型。` +
      (noCap ? `有 ${noCap} 个上游没声明能力，加入后会标「未探测」，需要的话请手动补填。` : "") +
      "点行尾 ＋ 加入，－ 移除。";
    renderImportList();
  } catch (e) {
    $("importErr").textContent = `拉取失败：${e.message}`;
    $("importList").innerHTML = "";
  }
}

// ---------- 手填/编辑模型（R122：不再独立弹窗，住在模型面板第 2 个页签） ----------
function openModelEditor(modelIdx) {
  const ch = editCustomChannels[mgrChIdx];
  if (!ch) return;
  editModelIdx = typeof modelIdx === "number" ? modelIdx : -1;
  const m = editModelIdx >= 0 ? ch.models[editModelIdx] : null;
  const o = typeof m === "object" && m ? m : {};
  $("meId").value = m ? (typeof m === "string" ? m : m.id) : "";
  // 默认值一律留空：旧版新建时预填「1M / 64k / 三能力全勾」，保存即变成「上游声明」写进配置
  // 并进 /v1/models（R49 禁止编造）。拉不到就空着，由上游列表页签从上游拿或由用户自己填。
  $("meCtx").value = o.context_window ? formatTokenCount(parseTokens(o.context_window, 0)) : "";
  $("meOut").value = o.max_tokens ? formatTokenCount(parseTokens(o.max_tokens, 0)) : "";
  $("meEff").value = (o.reasoning_efforts || []).join(", ");
  $("meImg").checked = !!o.supports_images;
  $("meRsn").checked = !!o.supports_reasoning || (o.reasoning_efforts || []).length > 0;
  $("meTools").checked = typeof m === "string" ? true : o.supports_tools !== false;
  $("meErr").textContent = "";
  if (!$("modelPickOverlay").classList.contains("hidden") || m) switchPickTab("manual");
  if ($("meCapSrc")) $("meCapSrc").innerHTML = capSourceTag(o.cap_source) +
    (m ? "" : ' <span class="hint">新增模型默认不预填任何能力：留空保存就是「未探测」。</span>');
  setTimeout(() => $("meId").focus(), 50);
}

function saveModelEditor() {
  const ch = editCustomChannels[mgrChIdx];
  if (!ch) return;
  const id = $("meId").value.trim();
  if (!id) return ($("meErr").textContent = "请填入模型 ID");
  ch.models = ch.models || [];
  if (ch.models.some((m, j) => j !== editModelIdx && (typeof m === "string" ? m : m.id) === id)) {
    return ($("meErr").textContent = `该渠道下已存在模型 ${id}`);
  }
  // 思考档位：逗号/顿号/空格分隔都接受，去空去重保序
  const efforts = $("meEff").value.split(/[,，、\s]+/).map((x) => x.trim()).filter(Boolean)
    .filter((x, k, arr) => arr.indexOf(x) === k);
  const rec = {
    id,
    context_window: parseTokens($("meCtx").value, 0),
    max_tokens: parseTokens($("meOut").value, 0),
    supports_images: $("meImg").checked,
    supports_reasoning: $("meRsn").checked || efforts.length > 0,
    supports_tools: $("meTools").checked,
    reasoning_efforts: efforts,
  };
  if (efforts.length) rec.default_reasoning_effort = efforts[0];
  // 面板保存的就是人手填的值 ⇒ 标 "user"；一个字都没改（直接点确定）则保留原来源，
  // 避免把上游声明的能力误标成手填（那会让 tooltip 说「您手填」而逐辑上根本没动）。
  const prev = editModelIdx >= 0 && typeof ch.models[editModelIdx] === "object" ? ch.models[editModelIdx] : null;
  const dirty = !prev || ["context_window", "max_tokens", "supports_images", "supports_reasoning", "supports_tools"].some((k) => (prev[k] || 0) !== (rec[k] || 0))
    || ((prev.reasoning_efforts || []).join(",")) !== efforts.join(",");
  rec.cap_source = dirty ? "user" : (prev.cap_source || "user");
  if (!rec.context_window) delete rec.context_window;
  if (!rec.max_tokens) delete rec.max_tokens;
  if (editModelIdx >= 0) ch.models[editModelIdx] = rec; else ch.models.push(rec);
  editModelIdx = -1;
  renderCustomChList();
  renderImportList(); // 行尾的 ＋/− 状态要跟着变
  $("customChOk").textContent = "已更新，点击「保存全部配置」生效";
  $("customChErr").textContent = "";
}

// ---------- 自定义模型弹窗（R85） ----------
// 设置里只留一个「配置自定义模型」按钮，实际增删改全在这个弹窗里。
// editCustomBaseline 是打开时的快照，用来判「有没有改过」（R122：关闭要带保存语义）。
let editCustomBaseline = "";

function openCustomModels() {
  editCustomChannels = JSON.parse(JSON.stringify(state.custom_channels || []));
  editCustomBaseline = JSON.stringify(editCustomChannels);
  pendingRenames = [];
  renderCustomChList();
  $("customModelsOverlay").classList.remove("hidden");
}

// closeCustomModels 关闭（R122）：旧版直接把弹层藏起来，用户改完点「关闭」= 全部丢弃，
// 而按钮长得跟「确定」一样。现改成：有改动先保存（热生效），再刷新模型列表与费率页，
// 确保新 provider 当场出现在「模型列表和费率」里；保存失败则不关（错误得留在原地）。
async function closeCustomModels() {
  if (JSON.stringify(editCustomChannels) !== editCustomBaseline || pendingRenames.length) {
    const ok = await saveCustomChannels();
    if (!ok) return; // 保存失败：不关窗，错误已写在 customChErr
  }
  $("customModelsOverlay").classList.add("hidden");
}

// saveCustomChannels 提交当前编辑态 + 改名映射，回 true=成功。
// renames 不能不供：后端只比新旧两张表无法区分「改名」与「删一个 + 新增一个」，
// 后者会把旧名的真 key 丢到新名上（R122）。
async function saveCustomChannels() {
  try {
    const res = await api("/api/config/custom_channels", { channels: editCustomChannels, renames: pendingRenames });
    const n = (res && res.renamed) || 0;
    toast(n ? `自定义模型已保存（热生效），其中 ${n} 个渠道已改名` : "自定义模型已保存（热生效）");
    $("customChErr").textContent = "";
    $("customChOk").textContent = "已保存并立即生效";
    pendingRenames = [];
    editCustomBaseline = JSON.stringify(editCustomChannels);
    // 刷新两处口径：模型列表（state.models）与费率页（各渠道模型面），新渠道 must 当场出现
    await Promise.all([loadState(), loadFees()]);
    return true;
  } catch (e) {
    $("customChErr").textContent = e.message;
    $("customChOk").textContent = "";
    return false;
  }
}

// ---------- 能力搬运辅助（R119/R122）----------
// 上游 /models 尽力解析出的能力原样搬进 ModelConfig，拉不到的字段一律不写。
// 旧版在这里写死 1M/64k/全能力，面板与 /v1/models 于是把「不知道」说成「上游说的」
// ——R119 推翻。cap_source="api" 才能被当作声明展示（与后端 custom.ModelCap.ToModelConfig 同口径）。
function capToModelConfig(c) {
  const rec = { id: c.id };
  if (c.context_window) rec.context_window = c.context_window;
  if (c.max_tokens) rec.max_tokens = c.max_tokens;
  if (c.supports_images) rec.supports_images = true;
  if (c.supports_reasoning) rec.supports_reasoning = true;
  if (c.supports_tools === true || c.supports_tools === false) rec.supports_tools = c.supports_tools;
  if (c.reasoning_efforts && c.reasoning_efforts.length) rec.reasoning_efforts = c.reasoning_efforts.slice();
  if (c.default_reasoning_effort) rec.default_reasoning_effort = c.default_reasoning_effort;
  if (c.cap_source) rec.cap_source = c.cap_source;
  return rec;
}

// capSummaryHtml 上游行后面的能力摘要：拉到什么写什么，拉不到就标「未探测」。
// 这里绝不能出现「默认 1M」这类括号里补出来的字——那一行就是用户判断
// 「该不该手工补填」的唯一依据（R119，推翻旧版编造默认值）。
function capSummaryHtml(c) {
  if (!c) return `<span class="cm-meta cap-unknown" title="上游没给出该模型的能力/上下文信息">未探测</span>`;
  const bits = [];
  if (c.context_window) bits.push(`上下文 ${formatTokenCount(c.context_window)}`);
  if (c.max_tokens) bits.push(`输出 ${formatTokenCount(c.max_tokens)}`);
  if (c.supports_images) bits.push("识图");
  if (c.supports_reasoning) bits.push("思考");
  if (c.supports_tools === false) bits.push("无工具");
  if (c.reasoning_efforts && c.reasoning_efforts.length) bits.push(`档位 ${c.reasoning_efforts.join("/")}`);
  if (!bits.length) return `<span class="cm-meta cap-unknown" title="上游只给了模型 ID，没有能力字段">未探测</span>`;
  return `<span class="cm-meta cap-api">${esc(bits.join("·"))}</span>`;
}

// applyImportedCap 对「已添加」的模型只覆写能力字段（保留模型 ID 与其他改动）：
// 旧版导入把 1M/64k 这类编造值写进了配置，重新拉取后必须能就地把它们洗成上游真值，
// 否则用户只能删了重新加。
function applyImportedCap(i) {
  const ch = editCustomChannels[mgrChIdx];
  const row = upstreamModels[i];
  if (!ch || !row || !row.cap) return;
  const k = (ch.models || []).findIndex((m) => (typeof m === "string" ? m : m.id) === row.id);
  if (k < 0) return;
  const cap = capToModelConfig(row.cap);
  cap.id = row.id;
  ch.models[k] = cap;
  $("customChOk").textContent = `已用上游能力覆写 ${row.id}，点击「保存全部配置」生效`;
  renderCustomChList();
  renderImportList();
}


// validateBackupProxy 校验备用上游通道地址，返回 [url, err]（空串合法 = 关闭）。
// 判据与后端 backuplink.Parse 同源：仅 http/https/socks5，且必须有主机名。
function validateBackupProxy() {
  const v = $("backupProxyInput").value.trim();
  if (!v) return ["", ""];
  let u;
  try { u = new URL(v); } catch { return [null, `备用代理地址无效：${v}`]; }
  if (!["http:", "https:", "socks5:"].includes(u.protocol)) {
    return [null, `备用代理协议不支持（仅 http/https/socks5）：${v}`];
  }
  if (!u.hostname) return [null, `备用代理缺少主机名：${v}`];
  return [v, ""];
}

// testOczenKey 「测试」按钮：用输入框当前的候选 key（含脱敏值/空）调后端实测。
// 后端逻辑：候选 key 临时写入渠道 client → big-pickle 发最小对话 → 200/429 均算通过
// （200 = 配额正常；429 = 连通但匿名共享配额限流，属预期现象）；测试后恢复配置原值。
// 与真实对话同源（issue #117）：直连被地区拒时后端会自动改走备用通道，
// via_backup 标出答复来自哪个出口——否则用户配了代理点测试仍看到 403 会误以为功能没生效。
async function testOczenKey() {
  const btn = $("btnOczenTest");
  if (btn.disabled) return;
  btn.disabled = true;
  const old = btn.textContent;
  btn.textContent = "测试中…";
  $("proxyErr").textContent = "";
  try {
    let k = $("oczenKeyInput").value.trim();
    if (isMaskedKey(k)) k = ""; // 脱敏形态 = 未改动，用当前配置值测
    const r = await api("/api/config/oczen_test", { api_key: k });
    const via = r.via_backup ? "经备用通道" : "直连";
    if (r.ok) {
      toast(r.status === 200 ? `✓ OpenCodeZen 凭证可用（200，${via}）` : `✓ 连通正常（429 匿名限流，属预期，${via}）`);
    } else {
      const brief = (r.body || r.error || "").slice(0, 90).replace(/\s+/g, " ");
      // 403 且经直连 = 最可能是地区限制，而备用通道未配置/未生效：给出可行动提示
      const hint = (!r.via_backup && r.status === 403) ? "（未走备用通道；若已配代理仍为直连，说明本次不是地区拒绝或备用链路拨不动，详见日志）" : "";
      toast(`✗ 测试失败 HTTP ${r.status}${hint}：${brief}`);
    }
  } catch (e) {
    toast("✗ 测试失败：" + e.message);
  } finally {
    btn.disabled = false;
    btn.textContent = old;
  }
}

async function saveSettings() {
  // 1) 监听地址 + 管理密码（同请求提交：后端先存密码再切监听）
  let host = $("selHost").value;
  if (host === "__custom__") host = $("inHost").value.trim() || "127.0.0.1";
  const port = parseInt($("inPort").value, 10);
  const adminPass = $("adminPassInput").value.trim();
  const listenBody = { host, port };
  if (adminPass) listenBody.admin_password = adminPass; // 空 = 不改动，避免覆盖已设密码
  try {
    await api("/api/config/listen", listenBody);
  } catch (e) { toast(e.message); return; }
  // 刚设置/修改密码：旧会话已被作废，立即用新密码重新登录，保证本次保存的后续步骤可用。
  // （从「本机监听 + 无密码」切到 0.0.0.0 时鉴权刚启用，此前根本没有 cookie。）
  if (adminPass) {
    try {
      const r = await api("/api/auth/login", { password: adminPass });
      authSession = r.session || "";
    } catch (e) { toast(e.message); closeSettings(); showLogin("管理密码已变更，请重新登录"); return; }
  }

  // 2) 备用上游通道（先本地校验，失败阻断保存）+ oczen key（仅在用户改动过时提交，避免把脱敏回显值存回）
  const [proxy, perr] = validateBackupProxy();
  if (perr) { $("proxyErr").textContent = perr; toast(perr); return; }
  const body = { proxy };
  const kIn = $("oczenKeyInput");
  if (kIn.dataset.touched === "1") {
    let k = kIn.value.trim();
    // 值仍是脱敏形态（含 …）则视为未修改，保持服务端现值
    if (k && isMaskedKey(k)) k = undefined;
    if (k !== undefined) body.oczen_api_key = k; // undefined 时不携带字段 = 不改动；空串 = 清除回匿名
  }
  try {
    await api("/api/config/proxy", body);
  } catch (e) { toast(e.message); return; }

  // 3) 模型映射：优先读编辑器；编辑器从未展开过则用原值（保证「只改监听/渠道不碰映射」）
  let modelMap = state.compat?.model_map || {};
  if (!$("mapEditor").classList.contains("hidden")) {
    const [parsed, err] = parseMapText($("mapText").value);
    if (err) { $("mapErr").textContent = err; toast(err); return; }
    modelMap = parsed;
  }
  const defaultChannel = $("selCh").value;
  const maxTokensCap = parseInt($("inMaxTok").value, 10) || 0;
  try {
    await api("/api/config/compat", { default_channel: defaultChannel, max_tokens_cap: maxTokensCap, model_map: modelMap });
  } catch (e) { toast(e.message); return; }

  // 4) 思考链防癫开关（独立端点即时生效）
  const loopGuardOn = $("chkLoopGuard").checked;
  if (loopGuardOn !== (state.loop_guard !== false)) {
    try {
      await api("/api/config/loop_guard", { on: loopGuardOn });
    } catch (e) { toast(e.message); return; }
  }

  // 4a) 悬空 tool_call 修补开关（独立端点即时生效；只影响转发前的请求体修补）
  const repairOn = $("chkRepairToolPairing").checked;
  if (repairOn !== (state.repair_tool_pairing !== false)) {
    try {
      await api("/api/config/repair_tool_pairing", { on: repairOn });
    } catch (e) { toast(e.message); return; }
  }

  // 4b) 临期口径（1/2/7，独立端点即时生效，后端会异步重刷一轮积分）
  const expDays = parseInt($("selExpiring").value, 10);
  if (expDays !== EXPIRING_DAYS || expDays !== (state.expiring_days ?? EXPIRING_DEF)) {
    try {
      await api("/api/config/expiring_days", { days: expDays });
      setExpiringDays(expDays);
    } catch (e) { toast(e.message); return; }
  }

  // 5) API-Key（最后保存：改 Key 可能影响当前会话的后续请求）
  try {
    await api("/api/config/api_key", { key: $("keyInput").value.trim() });
  } catch (e) { toast(e.message); return; }

  // 6) 密码已在第 1 步生效（会话已换新），无需再强制重登
  toast(adminPass ? "设置已保存，管理密码已生效" : "设置已保存");
  closeSettings();
  loadState();
}

// clearAdminPassword 「清除」按钮：关闭面板鉴权（仅环回监听允许，后端会校验）。
async function clearAdminPassword() {
  if (!confirm("确定清除管理密码？清除后面板将不再鉴权（仅允许监听 127.0.0.1）。")) return;
  try {
    await api("/api/config/admin_password", { password: "" });
  } catch (e) { toast(e.message); return; }
  authSession = "";
  toast("管理密码已清除，面板鉴权已关闭");
  closeSettings();
  await ensureSession();
}

// ---------- 账号设置弹层（显示名 + 出口） ----------
// 出口（账号级代理）只在 deepai 这类「Transport 真的按账号选出口」的渠道上有意义；
// 别的渠道写进去是静默无效 —— 那种「看起来配了」比不显示更坏，所以代理栏按渠道隐藏。
const PROXY_ACCT_CHANNELS = new Set(["deepai"]);
let acctSetUid = null;
let acctSetGroup = "";
let acctSetProxy0 = "";

function openRename(uid, currentName) {
  if (uid === "oczen-anon") { toast("OpenCodeZen 匿名通道账号不可改名"); return; }
  if (uid === "kilo-anonymous") { toast("Kilo 免费池账号不可改名"); return; }
  const a = ((state && state.accounts) || []).find((x) => x.uid === uid) || {};
  acctSetUid = uid;
  acctSetGroup = a.group || "";
  acctSetProxy0 = a.proxy || "";
  $("rnUid").textContent = shortUid(uid);
  $("rnInput").value = currentName === shortUid(uid) ? "" : (currentName || "");
  const canProxy = PROXY_ACCT_CHANNELS.has(acctSetGroup);
  $("acctProxyRow").classList.toggle("hidden", !canProxy);
  $("acctProxyInput").value = canProxy ? acctSetProxy0 : "";
  $("accountProxyOverlay").classList.remove("hidden");
  $("rnInput").focus();
}

function closeRename() {
  $("accountProxyOverlay").classList.add("hidden");
  if ($("acctProxyInput")) $("acctProxyInput").value = "";
  acctSetUid = null;
  acctSetGroup = "";
  acctSetProxy0 = "";
}

async function saveRename() {
  if (!acctSetUid) return;
  const nickname = $("rnInput").value.trim();
  if (!nickname) { toast("显示名不能为空"); return; }
  try {
    await api("/api/account/nickname", { uid: acctSetUid, nickname });
    // 出口只在「有出口语义」且真的改过时才提交：避免「只改显示名」顺手把已配的出口冲掉。
    if (PROXY_ACCT_CHANNELS.has(acctSetGroup)) {
      const proxy = ($("acctProxyInput").value || "").trim();
      if (proxy !== (acctSetProxy0 || "").trim()) {
        await api("/api/account/proxy", { channel: acctSetGroup, uid: acctSetUid, proxy });
        toast(proxy ? "出口已更新（下一次请求生效）" : "出口已清空，改为直连");
      }
    }
    toast("显示名已更新");
    closeRename();
    loadState();
  } catch (e) { toast(e.message); }
}

// ---------- 模型映射编辑器 ----------

// CHANNEL_PRESETS 各渠道的缺省建议映射（模型为该渠道常用/免费模型）。
// 用途：未绑定某渠道账号、或不知道该渠道有哪些模型时，给出可点选的起点。
const CHANNEL_PRESETS = {
  workbuddy:   { label: "Claude Code → workbuddy",  items: ["claude-* = workbuddy/glm-5.2", "claude-sonnet-* = workbuddy/kimi-k2.7"] },
  traework:    { label: "Codex → traework",          items: ["gpt-5* = traework/glm-5.2", "codex-* = traework/DeepSeek-V4-Pro"] },
  // TraeCode 与 TraeWork 共用账号，预设沿用 Codex 语义（面向代码场景的新版模型）。
  traecode:    { label: "Codex → traecode",          items: ["gpt-5* = traecode/deepseek-v4.1-flash", "codex-* = traecode/glm-5.3-flash"] },
  workbuddyai: { label: "Claude Code → workbuddyai", items: ["claude-* = workbuddyai/deepseek-v4.1-flash"] },
  qodercn:     { label: "→ qodercn",                 items: ["gpt-* = qodercn/glm-5.3"] },
  qodercom:    { label: "→ qodercom",                items: ["gpt-* = qodercom/glm-5.3"] },
  qwenwork:    { label: "→ qwenwork",                items: ["gpt-* = qwenwork/flash", "claude-* = qwenwork/pro"] },
  glm:         { label: "→ glm (智谱清言)",           items: ["gpt-* = glm/chatglm", "claude-* = glm/chatglm-think"] },
  oczen:       { label: "→ oczen (匿名免费)",        items: ["claude-* = oczen/mimo-v2.6-flash-free", "gpt-* = oczen/big-pickle"] },
};

// renderMapPresets 按当前已接入渠道渲染缺省建议按钮。
// 仅列出「已接入（有账号）」的渠道——未绑定的渠道点了也会因无账号而失败，不给误导性入口。
function renderMapPresets(channels) {
  const bound = new Set((state.accounts || []).map(a => a.group));
  // TraeCode 与 TraeWork 共用账号，账号列表里只会出现 traework；
  // 但 TraeCode 是可独立路由的渠道，其预设也应可见。
  if (bound.has("traework")) bound.add("traecode");
  const box = $("mapPresets");
  box.innerHTML = channels.filter(c => CHANNEL_PRESETS[c] && bound.has(c)).map(c => {
    const p = CHANNEL_PRESETS[c];
    return `<span class="btn tiny preset" data-ch="${c}" title="${esc(p.items.join("\n"))}">${esc(p.label)}</span>`;
  }).join(" ") || `<span class="hint">（尚未接入任何渠道，先在账号管理添加账号）</span>`;
  box.querySelectorAll(".preset").forEach(b => {
    b.onclick = () => {
      const p = CHANNEL_PRESETS[b.dataset.ch];
      // 追加尚未存在的行，避免重复插入
      const cur = $("mapText").value.split(/\r?\n/).map(s => s.trim()).filter(Boolean);
      const have = new Set(cur.map(l => l.split("=")[0].trim()));
      const add = p.items.filter(it => !have.has(it.split("=")[0].trim()));
      if (!add.length) { toast(`${p.label} 的建议映射已存在`); return; }
      $("mapText").value = cur.concat(add).join("\n");
    };
  });
}

// toggleMapEditor 展开/收起映射编辑器。
function toggleMapEditor() {
  $("mapEditor").classList.toggle("hidden");
}

// parseMapText 校验编辑器内容，返回 (modelMap, 错误信息)。
// 语法错误就地提示并阻断保存，不再弹 prompt 循环。
function parseMapText(raw) {
  const map = {};
  const channels = new Set(state.compat?.channels || []);
  for (const line0 of raw.split(/\r?\n/)) {
    const line = line0.trim();
    if (!line || line.startsWith("#")) continue;
    const idx = line.indexOf("=");
    if (idx < 0) return [null, `格式错误（缺少 =）：${line}`];
    const k = line.substring(0, idx).trim(), v = line.substring(idx + 1).trim();
    if (!k || !v) return [null, `格式错误（键或值为空）：${line}`];
    const vi = v.indexOf("/");
    if (vi <= 0 || !v.substring(vi + 1).trim()) return [null, `映射目标必须是「渠道/模型」形式：${v}`];
    const ch = v.substring(0, vi);
    if (channels.size && !channels.has(ch)) {
      return [null, `未知渠道「${ch}」；已知渠道：${[...channels].join(", ")}`];
    }
    if (map[k] !== undefined) return [null, `重复的键：${k}`];
    map[k] = v;
  }
  return [map, ""];
}

// ---------- 复制到剪贴板 ----------
async function copyText(text, label) {
  try {
    await navigator.clipboard.writeText(text);
    toast(`${label}已复制到剪贴板`);
  } catch (e) {
    // 降级方案：execCommand
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    try {
      document.execCommand("copy");
      toast(`${label}已复制到剪贴板`);
    } catch (err) {
      toast("复制失败，请手动复制");
    }
    document.body.removeChild(ta);
  }
}
function openHelp() { $("helpOverlay").classList.remove("hidden"); }
function closeHelp() { $("helpOverlay").classList.add("hidden"); }
function openAbout() { $("aboutOverlay").classList.remove("hidden"); }
function closeAbout() { $("aboutOverlay").classList.add("hidden"); }

// ---------- 通用确认框 ----------
function confirmDialog(msg, onOk) {
  $("confirmMsg").textContent = msg;
  $("confirmOverlay").classList.remove("hidden");
  $("btnConfirmOk").onclick = () => { $("confirmOverlay").classList.add("hidden"); onOk(); };
  $("btnConfirmCancel").onclick = () => $("confirmOverlay").classList.add("hidden");
}

// ---------- 事件绑定 ----------
function bind() {
  $("btnAddWB").onclick = () => promptLogin("workbuddy");
  $("btnAddWBAI").onclick = () => promptLogin("workbuddyai");
  $("btnAddTrae").onclick = () => promptLogin("traework");
  $("btnAddQoderCN").onclick = () => promptLogin("qodercn");
  $("btnAddQoderCOM").onclick = () => promptLogin("qodercom");
  $("btnAddQwen").onclick = () => promptLogin("qwenwork");
  $("btnAddMonkeyCode").onclick = () => promptLogin("monkeycode");
  $("btnAddRaccoon").onclick = () => promptLogin("raccoon");
  $("btnAddLoomy").onclick = () => promptLogin("loomy");
  $("btnAddGLM").onclick = () => startGLMLogin();
  $("btnGLMSubmit").onclick = submitGLMToken;
  $("btnGLMCancel").onclick = cancelGLMLogin;
  $("btnGLMToggleManual").onclick = () => $("glmManual").classList.toggle("hidden");
  $("btnAddCline").onclick = () => promptLogin("cline");
  $("btnClineSubmit").onclick = submitClineKey;
  $("btnClineCancel").onclick = () => $("clineOverlay").classList.add("hidden");
  $("btnAddTeleAgent").onclick = () => promptLogin("teleagent");
  $("btnTeleAgentSubmit").onclick = submitTeleAgentToken;
  $("btnTeleAgentCancel").onclick = () => $("teleAgentOverlay").classList.add("hidden");
  $("btnAddComate").onclick = () => openComateDialog();
  $("btnComateQrStart").onclick = () => startComateQr();
  $("btnAddDoubao").onclick = () => openDoubaoDialog();
  $("btnDoubaoQrStart").onclick = () => startDoubaoQr();
  $("btnDoubaoCancel").onclick = () => closeDoubaoDialog();
  $("btnDoubaoManualToggle").onclick = () => {
    const box = $("doubaoManual");
    const show = box.classList.contains("hidden");
    box.classList.toggle("hidden", !show);
    $("btnDoubaoManualToggle").textContent = show ? "收起手工方式" : "展开手工方式";
    if (show) setTimeout(() => $("doubaoCookieInput").focus(), 30);
  };
  $("btnDoubaoCookie").onclick = () => submitDoubaoCookie();
  $("btnComateBrowserStart").onclick = () => startComateBrowser();
  $("btnComateSubmit").onclick = submitComateSID;
  $("btnComateCancel").onclick = cancelComateLogin;
  $("btnComateToggleManual").onclick = () => $("comateManual").classList.toggle("hidden");
  $("btnAddLingxi").onclick = () => promptLogin("lingxi");
  $("btnLingxiSubmit").onclick = submitLingxiSID;
  $("btnLingxiCancel").onclick = () => $("lingxiOverlay").classList.add("hidden");
  $("btnAddModelScope").onclick = () => promptLogin("modelscope");
  $("btnAddModelScopeAI").onclick = () => promptLogin("modelscopeai");
  $("btnAddChatGPT").onclick = () => promptLogin("chatgpt");
  $("btnAddDeepAI").onclick = () => promptLogin("deepai");
  // 四段入口**全部**必须绑上处理函数（死按钮事故已发生 3 次，ui-static-check 有护栏）。
  $("btnDeepAILogin").onclick = startDeepAIBrowserLogin;
  $("btnDeepAICallbackSubmit").onclick = submitDeepAICallback;
  $("btnDeepAIImport").onclick = importDeepAIDesktop;
  $("btnDeepAIKeySubmit").onclick = submitDeepAIKey;
  $("btnDeepAICancel").onclick = closeDeepAIDialog;
  $("btnMsSubmit").onclick = submitMsToken;
  $("btnCgptSubmit").onclick = submitChatGPTAuth;
  $("btnCgptImport").onclick = importChatGPTFromDir;
  $("btnCgptCancel").onclick = closeChatGPTPasteDialog;
  $("btnMsCancel").onclick = closeMsDialog;
  $("btnAddOfficeAce").onclick = () => promptLogin("officeace");
  $("btnAddMiniMax").onclick = () => promptLogin("minimax");
  $("btnAddLobsterAI").onclick = () => promptLogin("lobsterai");
  $("btnAddZCode").onclick = () => promptLogin("zcode");
  $("btnAddGemini").onclick = () => promptLogin("gemini");
  $("btnAddCodeArts").onclick = () => promptLogin("codearts");
  $("btnCheckinAll").onclick = checkinAll;
  $("btnRefreshAll").onclick = refreshAll;
  $("btnAddTime").onclick = addTime;
  $("btnTimeOk").onclick = commitTime;
  $("btnTimeCancel").onclick = closeTimeEditor;
  $("timePicker").onkeydown = (e) => {
    if (e.key === "Enter") { e.preventDefault(); commitTime(); }
    else if (e.key === "Escape") { e.preventDefault(); closeTimeEditor(); }
  };
  // 点选择器之外的地方即收起（与其它浮层同口径：不落库、不留半开状态）
  document.addEventListener("click", (e) => {
    const ed = $("timeEditor");
    if (ed.hidden) return;
    const t = e.target;
    if (ed.contains(t) || t === $("btnAddTime")) return;
    closeTimeEditor();
  });
  $("btnCopyUrl").onclick = copyUrl;
  $("btnSubmitCallback").onclick = submitCallback;
  $("btnCancelLogin").onclick = cancelLogin;
  bindLoomyDialog(); // Loomy 短信登录弹层（R180：表单在面板里，不再 window.open 本机引导页）
  $("btnRefreshFees").onclick = refreshFees;
  // 模型查找面板（纯前端）：入口按钮 + 关闭 + 输入即过滤 + 结果点击复制完整 ID。
  $("btnModelSearch").onclick = openModelSearch;
  $("btnModelSearchClose").onclick = closeModelSearch;
  // 设置弹层内「模型降级链 / 思考强度」标题右侧的查找入口：与首页共用同一套弹层与渲染，
  // 故只做入口接线（这些按钮在动态渲染的配置区之外，属静态 DOM，用属性选择器统一绑定）。
  for (const el of document.querySelectorAll("[data-model-search]")) {
    el.onclick = openModelSearch;
  }
  $("modelSearchOverlay").onclick = (e) => { if (e.target === $("modelSearchOverlay")) closeModelSearch(); };
  $("modelSearchOverlay").onkeydown = (e) => { if (e.key === "Escape") closeModelSearch(); };
  $("modelSearchInput").oninput = (e) => renderModelSearch(e.target.value);
  $("modelSearchInput").onkeydown = (e) => { if (e.key === "Escape") closeModelSearch(); };
  $("modelSearchList").onclick = (e) => {
    const row = e.target.closest(".ms-row");
    if (row) copyText(row.dataset.mid, "模型 ID");
  };
  $("modelSearchList").onkeydown = (e) => {
    if (e.key !== "Enter" && e.key !== " ") return;
    const row = e.target.closest(".ms-row");
    if (row) { e.preventDefault(); copyText(row.dataset.mid, "模型 ID"); }
  };
  $("chkAutostart").onchange = toggleAutostart;
  $("chkBodyLog").onchange = toggleBodyLog;
  $("btnAdminLogout").onclick = () => logout();
  $("btnClearAdminPass").onclick = clearAdminPassword;
  $("btnAdminLogin").onclick = submitLogin;
  $("adminLoginPass").onkeydown = (e) => { if (e.key === "Enter") submitLogin(); };

  $("apiAddr").onclick = () => {
    const v = $("apiAddr").querySelector(".val").textContent;
    copyText(v, "OpenAI 接口地址");
  };
  $("apiKeyDisplay").onclick = () => {
    const v = $("apiKeyDisplay").dataset.key;
    if (v === undefined || v === "") { toast("当前未设置 API-Key"); return; }
    copyText(v, "API-Key");
  };
  // 顶栏齿轮进入统一设置（点击地址/Key 文本仍为复制）
  $("btnSettings").onclick = openSettings;

  // 统一设置弹层
  $("btnSettingsSave").onclick = saveSettings;
  $("btnSettingsCancel").onclick = closeSettings;
  $("btnCompatMap").onclick = toggleMapEditor;
  $("selHost").onchange = () => {
    $("customHostRow").classList.toggle("hidden", $("selHost").value !== "__custom__");
    syncListenRisk(); // 监听地址变化 → 实时间同步警告条与必填星号
  };
  // 自定义主机名边输边判（可能一开始就填着非本机地址）
  $("inHost").addEventListener("input", syncListenRisk);
  $("keyInput").addEventListener("keydown", (e) => { if (e.key === "Enter") saveSettings(); });

  // 显示名修改弹层
  $("btnRenameSave").onclick = saveRename;
  $("btnRenameCancel").onclick = closeRename;
  $("rnInput").addEventListener("keydown", (e) => { if (e.key === "Enter") saveRename(); });
  // oczen key 用户改动标记：避免把脱敏回显值误存回
  $("oczenKeyInput").addEventListener("input", (e) => { e.target.dataset.touched = "1"; });
  $("btnOczenTest").onclick = testOczenKey;

  // 模型降级链：添加规则 / 保存 / 列表内事件委托（删规则、删备胎、追加备胎、回车添加、拖拽排序）
  $("btnFbAdd").onclick = () => {
    const from = $("fbFromInput").value.trim();
    if (!/^[^/]+\/.+/.test(from)) { $("fbErr").textContent = "主力模型ID 需为 channel/model 形式（如 workbuddyai/deepseek-v4.1-flash）"; return; }
    if (fbRules.some((r) => r.from === from)) { $("fbErr").textContent = `主模型 ${from} 已有规则（每个主模型只允许一条）`; return; }
    const [tos, err] = parseModelList($("fbToInput").value);
    if (err) { $("fbErr").textContent = err; return; }
    if (tos.length === 0) { $("fbErr").textContent = "至少填一个备胎模型ID"; return; }
    // 自环预过滤：只剔除「新 from 自身」（其他规则的主力合法，必须保留）；
    // renderFbList 兜底同规则，此处前置只为给即时反馈。
    const kept = tos.filter((t) => !fbSelfLoop(from, t));
    if (kept.length === 0) { $("fbErr").textContent = "备胎只有自环项（备胎不能等于本规则的主力），请更换备胎"; return; }
    if (kept.length < tos.length) toast(`已剔除 ${tos.length - kept.length} 个自环备胎`);
    fbRules.push({ from, to: kept, name: "" });
    $("fbFromInput").value = ""; $("fbToInput").value = "";
    renderFbList(); // 内部先 fbSanitize：自环兜底（预过滤后此处不再剔除）
  };
  $("btnFbSave").onclick = saveModelFallback;
  $("fbList").addEventListener("click", async (e) => {
    const copyAlias = e.target.closest("[data-copy-alias]");
    if (copyAlias) {
      const r = fbRules[+copyAlias.dataset.copyAlias];
      if (r && r.name) copyText(r.name, "别名");
      return;
    }
    const addBtn = e.target.closest("[data-add-to]");
    if (addBtn) {
      const i = +addBtn.dataset.addTo;
      const inp = document.querySelector(`.fb-to-add[data-add-idx="${i}"]`);
      const [tos, err] = parseModelList(inp && inp.value);
      if (err) { $("fbErr").textContent = err; return; }
      if (tos.length === 0) { $("fbErr").textContent = "先在输入框填备胎模型ID 再点 ＋"; return; }
      fbAppendTo(i, tos);
      renderFbList();
      return;
    }
    const delTo = e.target.closest("[data-del-to]");
    if (delTo) {
      const [i, j] = delTo.dataset.delTo.split(":").map(Number);
      fbRules[i].to.splice(j, 1);
      renderFbList();
      return;
    }
    const delRule = e.target.closest("[data-del-rule]");
    if (delRule) {
      fbRules.splice(+delRule.dataset.delRule, 1);
      renderFbList();
    }
  });
  // 行内备胎输入框回车 = 追加到该规则（事件委托 keydown）；主模型输入框回车 = blur 确认。
  // combobox 的 Enter 在下拉开着时已被其自身 stopPropagation 消化，走到这里的必是「下拉关闭态」。
  $("fbList").addEventListener("keydown", (e) => {
    if (e.key !== "Enter") return;
    if (e.target.classList.contains("fb-from-edit")) { e.target.blur(); return; }
    if (!e.target.classList.contains("fb-to-add")) return;
    const i = +e.target.dataset.addIdx;
    const [tos, err] = parseModelList(e.target.value);
    if (err) { $("fbErr").textContent = err; return; }
    if (tos.length === 0) return;
    fbAppendTo(i, tos);
    renderFbList();
  });
  // 行内主模型 ID 编辑：change（失焦/回车后 blur）提交——形态校验 + 主模型唯一性校验，
  // 失败回滚输入框；成功写回 fbRules 并滤掉与新 from 自环的备胎，重渲染刷新 title。
  $("fbList").addEventListener("change", (e) => {
    if (!e.target.classList.contains("fb-from-edit")) return;
    const i = +e.target.dataset.editIdx;
    const from = String(e.target.value || "").trim();
    const cur = fbRules[i].from;
    if (!from || from === cur) { e.target.value = cur; return; }
    if (!/^[^/]+\/.+/.test(from)) { $("fbErr").textContent = `主力模型ID ${from} 需为 channel/model 形式（如 workbuddyai/deepseek-v4.1-flash）`; e.target.value = cur; return; }
    if (fbRules.some((r, k) => k !== i && r.from === from)) { $("fbErr").textContent = `主模型 ${from} 已有规则（每个主模型只允许一条）`; e.target.value = cur; return; }
    fbRules[i].from = from;
    fbRules[i].to = fbRules[i].to.filter((t) => !fbSelfLoop(from, t));
    renderFbList();
  });
  // 行内别名编辑：change（失焦/回车）提交——非法则回滚输入框并报错，合法写回编辑态。
  // 校验口径与后端同源；重名/与 model_map 或渠道名冲突等硬拒只在保存时由后端点名。
  $("fbList").addEventListener("change", (e) => {
    if (!e.target.classList.contains("fb-name-edit")) return;
    const i = +e.target.dataset.nameIdx;
    const nm = String(e.target.value || "").trim();
    if (!nm) { fbRules[i].name = ""; renderFbList(); return; }
    if (nm.includes("/") || /[\s,*，　]/.test(nm)) {
      $("fbErr").textContent = `别名 ${nm} 不能含 / 、空白、逗号或 *（大小写敏感：Fast ≠ fast）`;
      e.target.value = fbRules[i].name || "";
      return;
    }
    fbRules[i].name = nm;
    renderFbList();
  });
  // 备胎 chip 拖拽排序（委托在 #fbList；仅同规则内拖动）。drop 后就地 splice fbRules[i].to
  // 并重渲染（chip 序号随之刷新）；只改编辑态，点「保存降级链」才落盘。
  // 从 × 删除链接起手不拖（chip 内 a[data-del-to] 命中时跳过 dragstart）。
  let fbDragSrc = null; // { i, j, el }
  $("fbList").addEventListener("dragstart", (e) => {
    const chip = e.target.closest(".fb-to-chip");
    if (!chip || e.target.closest("[data-del-to]")) { e.preventDefault(); return; }
    const [i, j] = chip.dataset.chip.split(":").map(Number);
    fbDragSrc = { i, j, el: chip };
    chip.classList.add("dragging");
    try { e.dataTransfer.setData("text/plain", "x"); e.dataTransfer.effectAllowed = "move"; } catch (err) {}
  });
  $("fbList").addEventListener("dragover", (e) => {
    if (!fbDragSrc) return;
    e.preventDefault();
    const chip = e.target.closest(".fb-to-chip");
    // 清掉上一轮指示条，再按指针相对 chip 左右半标记插入位
    document.querySelectorAll(".fb-to-chip.drop-before,.fb-to-chip.drop-after").forEach((c) => c.classList.remove("drop-before", "drop-after"));
    if (!chip || chip === fbDragSrc.el) return;
    const r = chip.getBoundingClientRect();
    chip.classList.add(e.clientX - r.left < r.width / 2 ? "drop-before" : "drop-after");
  });
  $("fbList").addEventListener("drop", (e) => {
    e.preventDefault();
    const chip = e.target.closest(".fb-to-chip");
    const mark = document.querySelector(".fb-to-chip.drop-before, .fb-to-chip.drop-after");
    if (chip && mark && fbDragSrc && chip.dataset.chip && fbDragSrc.el.dataset.chip) {
      const [si, sj] = fbDragSrc.el.dataset.chip.split(":").map(Number);
      const [ti] = chip.dataset.chip.split(":").map(Number);
      if (si === ti) { // 仅同规则内拖动
        const before = mark.classList.contains("drop-before");
        let dj = +chip.dataset.chip.split(":")[1] + (before ? 0 : 1);
        const arr = fbRules[si].to;
        const [moved] = arr.splice(sj, 1);
        if (dj > sj) dj--; // 移除原位后修正目标下标
        arr.splice(dj, 0, moved);
        renderFbList();
        toast("顺序已调整（序号已同步），点「保存降级链」生效");
      }
    }
    document.querySelectorAll(".fb-to-chip.drop-before,.fb-to-chip.drop-after").forEach((c) => c.classList.remove("drop-before", "drop-after"));
    fbDragSrc = null;
  });
  $("fbList").addEventListener("dragend", () => {
    if (fbDragSrc) fbDragSrc.el.classList.remove("dragging");
    fbDragSrc = null;
    document.querySelectorAll(".fb-to-chip.drop-before,.fb-to-chip.drop-after").forEach((c) => c.classList.remove("drop-before", "drop-after"));
  });

  // 思考强度：添加映射 / 保存 / 列表内删除 / 回车添加
  $("btnEffAdd").onclick = () => {
    const model = $("effModelInput").value.trim();
    const effort = $("effEffortInput").value.trim();
    if (!model) { $("effErr").textContent = "模型ID 不能为空（全局默认请在上方「全局默认」行填）"; return; }
    if (model === "*") { $("effErr").textContent = "* 是全局默认专用键，请在上方「全局默认」行填"; return; }
    if (!effort) { $("effErr").textContent = "思考档位不能为空"; return; }
    if (effRules.some((r) => r.model === model)) { $("effErr").textContent = `模型 ${model} 已有档位（每个模型只允许一条）`; return; }
    effRules.push({ model, effort });
    $("effModelInput").value = ""; $("effEffortInput").value = "";
    renderEffList();
  };
  $("btnEffSave").onclick = saveReasoningEfforts;
  $("effList").addEventListener("click", (e) => {
    const del = e.target.closest("[data-del-eff]");
    if (del) {
      effRules.splice(+del.dataset.delEff, 1);
      renderEffList();
    }
  });

  // 配置区模糊搜索下拉接线（静态输入框一次性挂；行内输入框由 attachFbPickers 每轮重挂）。
  // 回车链：底部主力框 → 跳备胎框；备胎框 → 添加规则；映射模型框 → 跳档位框；档位框 → 添加映射。
  attachModelPicker($("fbFromInput"), {
    excludeSet: () => fbFromSet(), // 主力唯一：已配置的主力从主力候选隐藏（重复由下方添加校验兜底）
    enterAction: () => $("fbToInput").focus(),
  });
  attachModelPicker($("fbToInput"), {
    stayOpen: true, multiAccum: true, // 累积多选：点选逐个逗号追加，末段继续搜
    // 底栏备胎框属于「尚未创建的规则」，其自环候选 = 待提交的 from（实时取，主力框改动即同步）；
    // 已配置的其他规则主力必须留在候选中（重叠合法）。
    excludeSet: () => fbSelfExclude($("fbFromInput").value),
    enterAction: () => $("btnFbAdd").onclick(),
  });
  attachModelPicker($("effModelInput"), { enterAction: () => $("effEffortInput").focus() });
  attachEffortPicker($("effGlobalInput"));
  attachEffortPicker($("effEffortInput"), { enterAction: () => $("btnEffAdd").onclick() });
  // 全局默认框手输/选择后即时刷新未保存提示（effRules 变化经 renderEffList 已覆盖）
  $("effGlobalInput").addEventListener("input", updateEffDirty);

  // 自定义渠道（R66）：测试、停用/启用、删除、添加、保存
  $("customChList").addEventListener("click", async (e) => {
    const editChBtn = e.target.closest("[data-edit-custom]");
    if (editChBtn) {
      openChannelEditor(+editChBtn.dataset.editCustom);
      return;
    }
    // 模型行：编辑（进模型面板的手填页签，R122）
    const editModelBtn = e.target.closest("[data-edit-model-in]");
    if (editModelBtn) {
      const [ci, mi] = editModelBtn.dataset.editModelIn.split(":").map(Number);
      openModelPick(ci, "manual", mi);
      return;
    }
    const delModelBtn = e.target.closest("[data-del-model-in]");
    if (delModelBtn) {
      const [ci, mi] = delModelBtn.dataset.delModelIn.split(":").map(Number);
      const ch = editCustomChannels[ci];
      if (ch && ch.models && ch.models[mi] !== undefined) {
        ch.models.splice(mi, 1);
        renderCustomChList();
        $("customChOk").textContent = "已移除模型，点「保存」生效";
      }
      return;
    }
    // Provider 行：「＋ 模型」直接进面板上游列表页签（R122：导入与手填已合并）
    const addModelBtn = e.target.closest("[data-add-model-in]");
    if (addModelBtn) {
      openModelPick(+addModelBtn.dataset.addModelIn, "api");
      return;
    }
    const delBtn = e.target.closest("[data-del-custom]");
    if (delBtn) {
      const idx = +delBtn.dataset.delCustom;
      editCustomChannels.splice(idx, 1);
      renderCustomChList();
      return;
    }
    // Provider 行的脱敏 key 位：点一下复制完整明文（R119）
    const keyChip = e.target.closest(".cm-key");
    if (keyChip && keyChip.dataset.chName) copyCustomKey(keyChip.dataset.chName);
  });

  // R82：新增渠道走独立弹窗（不再依赖底部输入行）
  $("btnCustomAdd").onclick = () => openChannelEditor(-1);
  // ---- 自定义模型弹窗（R85）----
  $("btnOpenCustomModels").onclick = () => openCustomModels();
  // 关闭 = 有改动先保存（R122），与「保存」区别只在关掉窗口；保存失败不关窗。
  $("btnCustomClose").onclick = () => closeCustomModels();
  $("btnCustomSave").onclick = () => saveCustomChannels();
  $("customModelsOverlay").onclick = (e) => { if (e.target === $("customModelsOverlay")) closeCustomModels(); };


  // ---- 渠道编辑弹窗（R82） ----
  $("btnCeCancel").onclick = () => closeChannelEditor();
  $("btnCeSniff").onclick = () => sniffFromEditor(); // R121：规范化 + 确认真实端点，结论回填输入框
  $("btnCeSave").onclick = () => saveChannelEditor();
  $("channelEditorOverlay").onclick = (e) => { if (e.target === $("channelEditorOverlay")) closeChannelEditor(); };
  $("ceURL").onkeydown = (e) => { if (e.key === "Enter") saveChannelEditor(); };

  // ---- 模型面板（R122：上游列表 + 手填合成一个 tab panel）----
  $("btnPickClose").onclick = () => closeModelPick();
  $("modelPickOverlay").onclick = (e) => { if (e.target === $("modelPickOverlay")) closeModelPick(); };
  $("modelPickOverlay").addEventListener("click", (e) => {
    const t = e.target.closest("[data-pick-tab]");
    if (!t) return;
    e.preventDefault();
    // 点「手动添加 / 编辑」要带一张干净表单进来（否则会看到上一个模型的残留值）
    if (t.dataset.pickTab === "manual") openModelEditor(-1);
    else switchPickTab("api");
  });
  $("btnImportAgain").onclick = () => loadUpstreamModels();
  $("btnMeSave").onclick = () => saveModelEditor();
  $("meId").onkeydown = (e) => { if (e.key === "Enter") saveModelEditor(); };
  // 行尾 ＋/− 与「更新能力」：列表整块重建，一律委托在容器上。
  // 不用 label 包 input（旧版双切换 Bug 就这来的），按钮就是按钮。
  $("importList").onclick = (e) => {
    const tg = e.target.closest("[data-pick-toggle]");
    if (tg) { togglePickModel(+tg.dataset.pickToggle); return; }
    const capBtn = e.target.closest("[data-apply-cap]");
    if (capBtn) applyImportedCap(+capBtn.dataset.applyCap);
  };
  $("importFilter").oninput = () => renderImportList();

  // 眼睛图标（R122）：编辑渠道时也能看明文，与复制链路同样「点一下才取那一条」。
  $("btnCeEye").onclick = () => toggleCeKeyEye();

  // 点击弹层空白处关闭
  $("settingsOverlay").onclick = (e) => { if (e.target === $("settingsOverlay")) closeSettings(); };
  $("accountProxyOverlay").onclick = (e) => { if (e.target === $("accountProxyOverlay")) closeRename(); };
  $("helpOverlay").onclick = (e) => { if (e.target === $("helpOverlay")) closeHelp(); };

  // 积分明细浮窗的外部关闭路径（✕ / 点浮窗之外 / Esc）：document 级委托，绑定一次。
  // 浮窗与账号卡片都会随时重建，委托不受重建影响。
  bindCreditDetailDismiss();

  $("btnHelp").onclick = openHelp;
  $("btnAbout").onclick = openAbout;
  $("btnHelpClose").onclick = closeHelp;
  $("btnAboutClose").onclick = closeAbout;

  // 登录确认弹层
  $("btnLoginConfirm").onclick = confirmLogin;
  $("btnLoginConfirmCancel").onclick = () => $("loginConfirmOverlay").classList.add("hidden");
  $("loginConfirmOverlay").onclick = (e) => { if (e.target === $("loginConfirmOverlay")) $("loginConfirmOverlay").classList.add("hidden"); };

  $("aboutOverlay").onclick = (e) => { if (e.target === $("aboutOverlay")) closeAbout(); };
}

// ---------- 用量与流水面板（变量声明必须在 init 执行前——bindUsage() 在 init 顶部调用） ----------
// usageDays 从 localStorage 恢复上次选择（今日/7日），刷新页面不重置回 7 日。
// 存储键与 TOAST_SEEN_KEY 同族（usage-range-seen）；非法值回退默认 7。
// ⚠️ 本段必须在 init() 之前执行：bindUsage() 在 init 顶部被调用并引用 usageDays，
//    若声明滞后于 init（IIFE 立即执行），let 处于暂时性死区（TDZ）会抛
//    ReferenceError 中断整个 init —— 实测表现：账号卡片/费率表全空白、
//    控制台报 "Cannot access 'usageDays' before initialization"。
const USAGE_DAYS_KEY = "usage-range-seen";
const USAGE_DAYS_VALID = [1, 7];
let usageDays = 7;
try {
  const v = parseInt(localStorage.getItem(USAGE_DAYS_KEY) || "", 10);
  if (USAGE_DAYS_VALID.includes(v)) usageDays = v;
} catch (e) { /* localStorage 不可用时保持默认 */ }
// persistUsageDays 落盘当前区间（不可用存储时静默失败，不阻塞功能）。
function persistUsageDays() {
  try { localStorage.setItem(USAGE_DAYS_KEY, String(usageDays)); } catch (e) { /* 忽略 */ }
}
let usageChart = null;    // token 折线图（echarts 实例）
let creditChart = null;   // 积分消耗折线图（echarts 实例）
let recentAll = [];       // 全量最近流水（分页源，时间升序）
let recentPage = 0;
let lastNames = {};       // 最近一次渲染的 uid→昵称表（翻页时复用）
const RECENT_PAGE_SIZE = 20;
const MODEL_TOP_N = 20;   // 模型榜只保留前 N 名

// ---------- 初始化 ----------
(async function init() {
  bind();
  bindMainTabs();
  bindUsage();
  // 会话探针（不返回 401）：未登录状态下只拉这接口，避免控制台报错
  try {
    const st = await api("/api/auth/state");
    if (st.auth_enabled && !st.auth_session) { showLogin(); return; }
    authSession = st.auth_session || "";
  } catch (e) { /* 探针失败走下面的常规加载（如代理拦截） */ }  loadUsage(); // 页面加载即拉取（首次渲染自动刷新，不依赖手动点击）
  await loadState(); // 状态瞬间返回
  await loadFees();  // 费率表用缓存/静态兜底，秒开
  // 运行统计：统计/请求日志 30s、运行日志 15s 常驻轮询
  // （不依赖当前 tab——里程碑 toast 要在任何 tab 下及时弹出；tab 切入时另有即时拉取）
  loadStats();
  setInterval(loadStats, STATS_POLL_MS);
  loadAppLog();
  setInterval(loadAppLog, APPLOG_POLL_MS);
})();

function fmtCredits(n) {
  if (n == null) return "-";
  return Number(n).toLocaleString("zh-CN");
}

function fmtTokensFull(n) {
  if (!n) return "0";
  if (n >= 1e8) return (n / 1e8).toFixed(2) + "亿";
  if (n >= 1e4) return (n / 1e4).toFixed(1) + "万";
  return Number(n).toLocaleString("zh-CN");
}

// fmtAxisTokens 坐标轴专用紧凑刻度：万/亿取整不带小数（刻度无需精度，悬浮明细仍用 fmtTokensFull）。
// 「8000.0万」这类长标签会撑爆 50px 网格边距、被画布裁成 0000.0万。
function fmtAxisTokens(n) {
  if (!n) return "0";
  if (n >= 1e8) return Math.round(n / 1e8) + "亿";
  if (n >= 1e4) return Math.round(n / 1e4) + "万";
  return String(Math.round(n));
}

// cacheCell 渲染「缓存利用率」单元格。**优雅降级的三态**（后端约定）：
//   cr_cov > 0 → 有上报样本，显示百分比（可准确到 0%，那是真没命中）
//   cr_cov = 0 → 上游不提供该维度（glm / raccoon 等）→ 显示「—」，**绝不显示 0%**
// 把「命中率为零」与「不知道」区分开是本列的核心要求：后者显示 0% 会误导用户
// 以为换渠道/改提示词就能改善，而实际上是上游根本不回报这个指标。
function cacheCell(r) {
  const cov = Number(r.cr_cov) || 0;
  if (cov <= 0) return `<span class="muted" title="该模型的上游不提供缓存命中字段（本工具不做估算）">—</span>`;
  const hit = Number(r.cr) || 0;
  const pct = (hit / cov) * 100;
  // 样本量少时刻意标低可信度：单次请求的命中率很可能不代表稳态
  const n = Number(r.cr_reqs) || 0;
  const tip = `命中 ${fmtTokensFull(hit)} / 上报请求 prompt ${fmtTokensFull(cov)}（${n} 次上报请求）`;
  const shown = pct >= 10 ? pct.toFixed(1) : pct.toFixed(2);
  return `<span class="cache-pct" title="${esc(tip)}">${shown}%</span>`;
}

// renderUsageCacheCard 汇总卡：无任何上报样本时显示「—」（同样不伪造 0%）
function renderUsageCacheCard(t) {
  const cov = Number(t.cr_cov) || 0;
  const el = $("ucCache");
  if (cov <= 0) { el.textContent = "—"; el.title = "当前窗口内没有渠道上报缓存字段"; return; }
  const pct = ((Number(t.cr) || 0) / cov) * 100;
  el.textContent = (pct >= 10 ? pct.toFixed(1) : pct.toFixed(2)) + "%";
  el.title = `命中 ${fmtTokensFull(t.cr)} / 上报请求 prompt ${fmtTokensFull(cov)}（${t.cr_reqs || 0} 次上报请求）；未上报的渠道不计入分母`;
}

async function loadUsage() {
  try {
    const st = await api(`/api/usage?days=${usageDays}`);
    if (st.disabled) {
      return;
    }
    renderUsage(st);
  } catch (e) { /* 统计加载失败不阻塞 */ }
}

function renderUsage(st) {
  $("ucTokens").textContent = fmtTokensFull(st.token.total);
  $("ucReqs").textContent = fmtCredits(st.token.requests);
  $("ucSpend").textContent = fmtCredits(st.credit.spend);
  $("ucEarn").textContent = fmtCredits(st.credit.earn);
  renderUsageCacheCard(st.token || {});
  syncUsageRangeActive(); // 高亮始终跟随 usageDays（含异步返回路径）

  renderModelTable(st.token.by_model || [], usageDays);
  renderCreditTab(st.credit || {});
  renderUsageChart(st);
  renderCreditChart(st.credit || {});
}

// syncUsageRangeActive 把「今日/7日」按钮高亮同步为当前 usageDays。
// 单一入口：初始化、点击切换、异步返回都走它，避免三处 toggle 竞态
// （此前点击后 loadUsage 异步返回时高亮被回写错误的 bug）。
function syncUsageRangeActive() {
  $("usageRange").querySelectorAll(".seg-btn").forEach((x) =>
    x.classList.toggle("active", parseInt(x.dataset.days, 10) === usageDays));
}

function renderModelTable(rows, days) {
  const tb = $("tblModels").querySelector("tbody");
  if (!rows.length) { tb.innerHTML = `<tr><td colspan="7" class="empty-cell">暂无数据（流水自本功能上线后开始记录）</td></tr>`; return; }
  const top = rows.slice(0, MODEL_TOP_N); // 前 20 名，已按 token 降序
  tb.innerHTML = top.map((r) => {
    const avg = days > 1 ? Math.round((r.pt + r.ct) / days) : (r.pt + r.ct);
    return `<tr>
      <td>${esc(r.model)}</td><td>${chBadge(r.channel)}</td>
      <td class="num">${fmtCredits(r.requests)}</td><td class="num">${fmtTokensFull(r.pt + r.ct)}</td>
      <td class="num">${fmtTokensFull(avg)}</td>
      <td class="num">${cacheCell(r)}</td><td class="num">${perfCellFor(r.channel, r.model)}</td></tr>`;
  }).join("");
}

function renderCreditTab(credit) {
  const entries = credit.entries || [];
  const names = credit.name_map || {};
  // 分页渲染流水（折线图由 renderCreditChart 基于同一份条目自算）
  recentAll = entries;
  recentPage = 0;
  lastNames = names;
  renderRecentPage(names);
  renderCreditChart(entries, names);
}

function renderRecentPage(names) {
  const kinds = { earn: "↑签到/发放", spend: "↓消耗", expire: "✖过期" };
  const pages = Math.max(1, Math.ceil(recentAll.length / RECENT_PAGE_SIZE));
  if (recentPage >= pages) recentPage = pages - 1;
  // 倒序展示（最新在前）：从尾部往前取当前页
  const end = recentAll.length - recentPage * RECENT_PAGE_SIZE;
  const start = Math.max(0, end - RECENT_PAGE_SIZE);
  const slice = recentAll.slice(start, end).reverse();
  $("recentList").innerHTML = slice.length
    ? slice.map((r) => `<div class="rline ${r.kind}">
        <span class="rtime">${fmtDateTime24(r.ts)}</span>
        <span class="rkind">${kinds[r.kind] || r.kind}</span>
        <span class="ramount">${fmtCredits(r.amount)}</span>
        <span class="racct">${chBadge(r.channel)} ${esc((names || {})[r.uid] || shortUid(r.uid))}</span>
        <span class="rname">${esc(r.note || "")}</span>
        <span class="rbal">余额 ${fmtCredits(r.balance)}</span></div>`).join("")
    : `<div class="muted" style="padding:8px">暂无流水</div>`;
  $("pgInfo").textContent = `${recentPage + 1} / ${pages}`;
  $("pgPrev").disabled = recentPage === 0;
  $("pgNext").disabled = recentPage >= pages - 1;
}

// makeChart 懒建 echarts 实例；CDN 不可达时在容器里显示提示并返回 null。
function makeChart(box, existing) {
  if (typeof echarts === "undefined") {
    box.textContent = "图表库加载失败（CDN 不可达），表格不受影响";
    return null;
  }
  return existing || echarts.init(box);
}

function renderUsageChart(st) {
  const box = $("usageChart");
  usageChart = makeChart(box, usageChart);
  if (!usageChart) return;
  const byDay = (st.token.by_day || []);
  const dates = byDay.map((d) => d.date);
  // 横轴就是后端下发的完整刻度序列（days=1 ⇒ 00:00~23:00，days=7 ⇒ 窗口内每天），
  // 不在前端再算一遍：刻度口径只能有一个来源，否则「桶补到哪」又会两处打架（R98）。
  // 渠道系列：取所有出现过的渠道并集，按区间总量降序（主力渠道排在图例最前）
  const totalOf = {};
  const chans = [...new Set(byDay.flatMap((d) => Object.keys(d.by_channel || {})))];
  for (const d of byDay) for (const [ch, v] of Object.entries(d.by_channel || {})) totalOf[ch] = (totalOf[ch] || 0) + v;
  chans.sort((a, b) => (totalOf[b] || 0) - (totalOf[a] || 0));
  // 区间内总量为 0 的渠道不画（连图例都不出现）。
  const active = chans.filter((ch) => (totalOf[ch] || 0) > 0);
  // 0 值一律画成 null（断点），不画成 0：
  //   · 画成 0 ⇒ 每个"该渠道没跑"的时刻都落一个 0 点，ECharts 用直线把它们串起来，
  //     于是图上恒有一条贴 X 轴的长线（用户实测：底部总有一条线）。
  //   · 画成 null ⇒ 该时刻不产生点，曲线只覆盖真正有量的时段（中间自然断开）。
  // 语义上也更准确：0 在这里表示"没观测到用量"，不是"观测到用量为 0"。
  const series = active.map((ch) => ({
    name: chLabel(ch), type: "line", smooth: true,
    itemStyle: { color: chColor(ch) }, lineStyle: { color: chColor(ch) },
    connectNulls: false,
    data: byDay.map((d) => { const v = d.by_channel[ch]; return v > 0 ? v : null; }),
  }));
  usageChart.setOption({
    color: active.map((ch) => chColor(ch)),
    tooltip: {
      trigger: "axis",
      // 全 0 的时刻点不弹悬浮（避免清晨无用量时一片 0 刷屏）；
      // 有数据时也过滤掉 0 值系列，只看当下真正在跑的渠道；
      // 并按该时刻用量从多到少排序（与图例「主力在前」同一口径，不再按系列声明序）。
      formatter: (params) => {
        const list = params.filter((p) => p.value > 0).sort((a, b) => b.value - a.value);
        if (!list.length) return "";
        const head = `<div style="font-weight:600;margin-bottom:4px">${esc(params[0].axisValue)}</div>`;
        return head + list.map((p) =>
          `<div>${p.marker}${esc(p.seriesName)}：${fmtTokensFull(p.value)}</div>`).join("");
      },
    },
    legend: { type: "scroll", data: series.map((s) => s.name),
      tooltip: { show: true } },
    grid: { left: 8, right: 20, top: 36, bottom: 28, containLabel: true },
    xAxis: { type: "category", data: dates },
    yAxis: { type: "value", axisLabel: { formatter: (v) => fmtAxisTokens(v) } },
    series,
  }, true);
  usageChart.resize();
}

// renderCreditChart 积分消耗折线图：按日聚合各账号 spend（原始条目自算），
// 只画消耗总量前 10 的账号；不含入项/过期。
function renderCreditChart(entries, names) {
  const box = $("creditChart");
  const spends = entries.filter((e) => e.kind === "spend");
  if (!spends.length) { box.style.display = "none"; if (creditChart) { creditChart.dispose(); creditChart = null; } return; }
  box.style.display = "";
  creditChart = makeChart(box, creditChart);
  if (!creditChart) return;
  // 按日（今日视图按小时）× 账号聚合
  const dates = usageAxisKeys(usageDays); // 固定整窗刻度，不是「只有消耗的时段」
  const keyOf = (ts) => (usageDays === 1 ? fmtHour(ts) : fmtDay(ts));
  const byAcct = {}; // uid -> {date: spend}
  const totals = {}; // uid -> 总消耗
  for (const e of spends) {
    const d = keyOf(e.ts);
    if (!dates.includes(d)) continue; // 窗口外条目（不应出现）不建桶，也不进 top10 统计
    (byAcct[e.uid] ||= {})[d] = (byAcct[e.uid][d] || 0) + -e.amount;
    totals[e.uid] = (totals[e.uid] || 0) + -e.amount;
  }
  // 消耗总量为 0 的账号不画（同 token 图口径）：只有退款的账号净消耗可能为 0，
  // 画出来就是一条贴 0 轴的长线。
  const top10 = Object.keys(totals).sort((a, b) => totals[b] - totals[a])
    .filter((uid) => (totals[uid] || 0) > 0).slice(0, 10);
  // 系列名带渠道前缀（跨渠道同名昵称可区分）：取该账号消耗条目中最多的渠道
  const mainChOf = (uid) => {
    const cnt = {};
    for (const e of spends) if (e.uid === uid) cnt[e.channel] = (cnt[e.channel] || 0) + 1;
    return Object.keys(cnt).sort((a, b) => cnt[b] - cnt[a])[0] || "";
  };
  // 同渠道多个账号时做颜色变体，保证 10 条线互不相同
  const colorByUid = {};
  const vIdx = {};
  for (const uid of top10) {
    const ch = mainChOf(uid);
    colorByUid[uid] = varyColor(chColor(ch), vIdx[ch] = (vIdx[ch] ?? -1) + 1);
  }
  const series = top10.map((uid) => ({
    name: `${chLabel(mainChOf(uid))} ${names[uid] || shortUid(uid)}`, type: "line", smooth: true,
    itemStyle: { color: colorByUid[uid] }, lineStyle: { color: colorByUid[uid] },
    connectNulls: false,
    // 同 token 图：0 值画成 null（断点），避免"该账号当天没消耗"被画成贴 0 轴的长线。
    data: dates.map((d) => { const v = byAcct[uid][d]; return v > 0 ? v : null; }),
  }));
  creditChart.setOption({
    color: top10.map((uid) => colorByUid[uid]),
    tooltip: {
      trigger: "axis", valueFormatter: (v) => fmtCredits(v),
      formatter: (params) => {
        // 同 token 图：悬浮按该时刻消耗从多到少排序，最大的一条在最上面。
        const list = params.filter((p) => p.value > 0).sort((a, b) => b.value - a.value);
        if (!list.length) return "";
        const head = `<div style="font-weight:600;margin-bottom:4px">${esc(params[0].axisValue)}</div>`;
        return head + list.map((p) =>
          `<div>${p.marker}${esc(p.seriesName)}：${fmtCredits(p.value)}</div>`).join("");
      },
    },
    legend: { type: "scroll", data: series.map((s) => s.name),
      tooltip: { show: true } },
    grid: { left: 8, right: 20, top: 36, bottom: 28, containLabel: true },
    xAxis: { type: "category", data: dates },
    yAxis: { type: "value", axisLabel: { formatter: (v) => fmtCredits(v) } },
    series,
  }, true);
  creditChart.resize();
}

// fmtDay 时间戳 → "09-21"（与 token 图 X 轴口径一致）
function fmtDay(ts) {
  const d = new Date(ts * 1000);
  return `${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

// fmtHour 时间戳 → "09:00"（今日视图的小时桶键，与后端 by_day 的 date 同形）
function fmtHour(ts) {
  const d = new Date(ts * 1000);
  return `${String(d.getHours()).padStart(2, "0")}:00`;
}

// usageAxisKeys 固定横轴刻度（R98）：
//   days=1 ⇒ 当天 00:00~23:00 共 24 个小时桶；days>1 ⇒ 窗口内每天（含今天）。
// **刻度只跟区间有关，与「当前几点」无关**——后端 ledger.Query 已按同一口径补齐空桶，
// 这里算一份是为了让积分图（自己按流水聚合，不走 by_day）跟 token 图刻度完全对齐。
function usageAxisKeys(days) {
  const now = new Date();
  const out = [];
  if (days === 1) {
    for (let h = 0; h < 24; h++) out.push(`${String(h).padStart(2, "0")}:00`);
    return out;
  }
  for (let i = days - 1; i >= 0; i--) {
    const d = new Date(now.getFullYear(), now.getMonth(), now.getDate() - i);
    out.push(`${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`);
  }
  return out;
}

// 主面板 tab 切换（账号管理 / 用量与流水 / 运行统计 / 模型列表和费率）
function bindMainTabs() {
  document.querySelectorAll(".main-tabs .mtab").forEach((b) => {
    b.onclick = () => {
      document.querySelectorAll(".main-tabs .mtab").forEach((x) => x.classList.toggle("active", x === b));
      $("mtabAccounts").classList.toggle("hidden", b.dataset.mtab !== "accounts");
      $("mtabUsage").classList.toggle("hidden", b.dataset.mtab !== "usage");
      $("mtabStats").classList.toggle("hidden", b.dataset.mtab !== "stats");
      $("mtabFees").classList.toggle("hidden", b.dataset.mtab !== "fees");
      // 切换主 tab 强制收起积分明细浮窗，避免残留浮在其他页签上
      closeCreditDetail();
      if (b.dataset.mtab === "usage") {
        loadUsage(); // 切到用量 tab 时拉最新（首次渲染自动刷新）
        if (usageChart) usageChart.resize();
        if (creditChart) creditChart.resize();
      }
      if (b.dataset.mtab === "stats") {
        loadStats(); // 切到运行统计 tab 时拉最新（后台 30s 轮询兜底）
        fitPlatCols(); // 之前隐藏时跳过测量，切回时按当前字号重算列宽
      }
    };
  });

  bindFeesTabs(); // 费率面板渠道标签切换（事件委托一次绑定）
  bindSummaryFilter(); // 积分汇总条 chip 点击筛选账号（事件委托一次绑定；**唯一**筛选入口）
  bindHiddenChannelButtons();
  applyAddAccountVisibility(); // 隐藏面板/按钮的首次应用
  // 功能按钮条的视图切换（卡片⇄列表）：按本地偏好回显高亮（默认卡片）。
  $("acctViewSeg").addEventListener("click", (e) => {
    const b = e.target.closest("[data-view]");
    if (b) setAcctView(b.dataset.view);
  });
  syncAcctViewSeg();
}

// 面板 tab / 范围切换事件（bind 末尾调用）
function bindUsage() {
  $("btnRefreshUsage").onclick = loadUsage;
  $("usageRange").querySelectorAll(".seg-btn").forEach((b) => {
    b.onclick = () => {
      usageDays = parseInt(b.dataset.days, 10);
      persistUsageDays(); // 记住选择，刷新不重置
      syncUsageRangeActive(); // 单一入口同步高亮
      loadUsage();
    };
  });
  syncUsageRangeActive(); // 初始高亮按恢复的 usageDays（localStorage 命中「今日」不显示 7日 高亮）
  document.querySelectorAll(".tabs .tab").forEach((b) => {
    b.onclick = () => {
      document.querySelectorAll(".tabs .tab").forEach((x) => x.classList.toggle("active", x === b));
      $("tabToken").classList.toggle("hidden", b.dataset.tab !== "token");
      $("tabCredit").classList.toggle("hidden", b.dataset.tab !== "credit");
      if (b.dataset.tab === "token" && usageChart) usageChart.resize();
      if (b.dataset.tab === "credit" && creditChart) creditChart.resize();
    };
  });
  $("pgPrev").onclick = () => { if (recentPage > 0) { recentPage--; renderRecentPage(lastNames); } };
  $("pgNext").onclick = () => { recentPage++; renderRecentPage(lastNames); };
  window.addEventListener("resize", () => { if (usageChart) usageChart.resize(); if (creditChart) creditChart.resize(); });
}

// ---------- 运行统计面板（第三个主 tab；数据来自 internal/stats 引擎的 /api/stats） ----------
const STATS_POLL_MS = 30000;   // 统计/请求日志轮询周期
const APPLOG_POLL_MS = 15000;  // 运行日志（app.log）轮询周期
const APPLOG_MAX_LINES = 200;  // 渲染上限（上游 /api/logs 最多回 300 行，前端再多不渲染）
const STATS_LOGS_URL = "/api/stats/logs?limit=15";
const TOAST_SEEN_KEY = "stats-toast-seen"; // 里程碑 toast 已读去重（localStorage，防每轮轮询重复弹）

// 小数积分（模型行）：整数走千分位，非整数保留两位
function fmtCreditS(x) {
  x = Number(x) || 0;
  return Number.isInteger(x) ? fmtCredits(x) : x.toFixed(2);
}
// tok/s 一位小数（≥100 取整）；0 值由调用方给「—」不解为 0 速度
function fmtPct(x) {
  if (!x) return "";
  return x >= 100 ? String(Math.round(x)) : x.toFixed(1);
}
// Trae 系渠道判定（TraeWork/TraeCode 共用账号积分池，上游 usage 帧不含单次积分 → 积分为分摊估算）
function isTraeChannel(model) {
  const s = String(model || "");
  const i = s.indexOf("/");
  return i > 0 && (s.slice(0, i) === "traework" || s.slice(0, i) === "traecode");
}

let statsRefreshing = false; // 防重入：上轮未完成时跳过本轮（防慢响应晚到覆盖新数据）
let statsWarned = false;     // 拉取失败只 warn 一次，避免控制台刷屏
let statsLastOk = "";        // 最近一次成功拉取时刻（失败角标要注明数据停止于何时）

// 更新角标：成功 → 记录时刻；失败 → 标红注明数据停止时间（陈旧数据必须可感知）
function stMarkUpdated() {
  const el = $("stUpdated");
  el.classList.remove("st-stale");
  el.textContent = "上次更新 " + (statsLastOk = new Date().toTimeString().slice(0, 8));
}
function stMarkStale() {
  const el = $("stUpdated");
  el.classList.add("st-stale");
  el.textContent = statsLastOk ? `拉取失败 · 数据停止于 ${statsLastOk}` : "拉取失败";
}

async function loadStats() {
  if (statsRefreshing) return;
  statsRefreshing = true;
  try {
    const [s, lg] = await Promise.all([
      api("/api/stats"),
      api(STATS_LOGS_URL).catch(() => null), // 失败保旧：跳过本轮渲染，不清空已渲染的请求日志
    ]);
    renderStats(s);
    renderAbnormal(s.abnormal || []);
    renderFallbacks(s.fallbacks || []);
    if (lg) renderLogs(lg.rows || []);
    stMarkUpdated();
  } catch (e) {
    stMarkStale();
    if (!statsWarned) { statsWarned = true; console.warn("运行统计加载失败：", e); }
  } finally {
    statsRefreshing = false;
  }
}

async function loadAppLog() {
  try {
    const d = await api("/api/logs");
    renderAppLog(d.lines || []);
  } catch (e) { /* 上游瞬时不可达：保留旧内容，下轮重试 */ }
}

// 汇总横条条目（标签 + 等宽数值 + 可选小字注解）
function stTkItem(label, val) {
  return `<span class="st-tk-item">${label} <span class="st-tk-val">${val}</span></span>`;
}

// perfLookup 运行统计引擎的「模型 → 速度」索引（key = "channel/model"）。
// 速度数据只存在于 stats 引擎内存（ledger 只扫文件、无速度字段），
// 用量 tab 展示平均速度时按此表匹配；键形与 stats 的 models[].model 一致。
let perfLookup = {};

// perfCellFor 按 "channel/model" 取速度单元格；无样本显示「—」（与运行统计同款三态）。
// 速度 = 最近窗口（默认 60 秒）的按秒分桶滑动速率，不是单请求平均：
// 上游每秒吞吐随繁忙程度变化，单请求比值与用户感知严重不符（R147）。
function perfCellFor(channel, model) {
  const m = perfLookup[channel + "/" + model];
  if (!m) return `<span class="muted" title="该模型最近窗口内无流式投递样本">—</span>`;
  const tps = Number(m.tok_per_sec) || 0;
  const ttfb = Number(m.avg_ttfb_ms) || 0;
  const parts = [];
  if (tps > 0) parts.push(fmtPct(tps) + " tok/s");
  if (ttfb > 0) parts.push(fmtCredits(ttfb) + "ms");
  if (!parts.length) return `<span class="muted" title="最近窗口内无流式投递样本">—</span>`;
  const win = Number(m.tput_window_sec) || 60;
  return `<span title="最近 ${win} 秒按秒分桶的投递速率（token ÷ ${win} 秒）；TTFB 样本 ${fmtCredits(m.perf_samples)} 次">${parts.join(" · ")}</span>`;
}

// buildPerfLookup 用 stats 快照的 models[] 建索引（30s 轮询时刷新）。
function buildPerfLookup(models) {
  const lk = {};
  for (const m of models || []) {
    if (m && m.model) lk[m.model] = m;
  }
  perfLookup = lk;
}

function renderStats(s) {
  const tu = s.token_usage || {};
  // 汇总横条已删（与合计行重复）：全池汇总数字全部由平台表合计行呈现，
  // 仅 >0 才出现的「今日作废/今日到期」也走合计行（列常年存在，零值置灰）。
  $("stMilestone").textContent = s.milestone_count > 0 ? `里程碑 ${s.milestone_count}×100分` : "";
  renderPlatformTable(s);
  // Token 多天行（今日情况标题右侧）
  $("stToken").innerHTML =
    stTkItem("Token 今日", fmtTokensFull(tu.today)) +
    stTkItem("7日", fmtTokensFull(tu.days7)) +
    stTkItem("30日", fmtTokensFull(tu.days30)) +
    stTkItem("请求 今日", fmtCredits(tu.req_today) + " / " + fmtCredits(tu.req_all)) +
    stTkItem("已记录", fmtCredits(tu.days) + " 天");
  renderRotation(s.rotation || []);
  renderExpiry(s.expiry || []);
  renderModels(s.models || []);
  buildPerfLookup(s.models || []); // 用量 tab 的速度列数据源（同源同频刷新）
  handleToasts(s.toasts || []);
}

// 平台表（今日情况主视图）：列 = #/平台/账号/当前积分/今日收入/今日消耗(净值)/今日作废/
// 今日消耗Token/今日到期/明日到期/7日内到期，末行合计。「今日消耗」= 差值花费 − 积分包到期作废
// （净值才是真消耗）；「今日作废」= ledger 当日 expire 流水（往回看：已经没了多少），
// 与「今日到期」（往前看：今晚余额里还有多少会没）是相反方向的两个口径，不能混为一列。
//
// 到期三列口径（2026-10-19 用户定义，后端 provider.ExpireBucketOf 同一实现）：
// 按**精确时刻**判定，桶的边界是**自然日**，且**次日 00:00:00 失效算今日**——
// 上游每日类额度（qwenwork valid_to、traework 签到 expire_time）就是次日零点失效，
// 归「明日」会让人以为还有一整天。列头 title 全部收敛到「今日情况」旁那一个 ? 角标，
// 避免同一套说明在四个地方各写一遍、改口径时漏改。
function renderPlatformTable(s) {
  const rows = s.platforms || [];
  if (!rows.length) { $("stPlat").innerHTML = ""; return; }
  let html = `<div class="st-plat-row st-plat-head">` +
    `<span class="st-plat-no">#</span>` +
    `<span class="st-plat-slot">平台</span>` +
    `<span class="st-plat-accts">账号</span>` +
    `<span class="st-plat-credits">当前积分</span>` +
    `<span class="st-plat-in">今日收入</span>` +
    `<span class="st-plat-out" title="花费差值扣除积分包到期作废后的净消耗">今日消耗</span>` +
    `<span class="st-plat-expd" title="今日已到期的积分包额度（已从余额消失，不是消耗）">今日作废</span>` +
    `<span class="st-plat-tokens">今日消耗Token</span>` +
    `<span class="st-plat-exp">今日到期</span>` +
    `<span class="st-plat-exp">明日到期</span>` +
    `<span class="st-plat-exp">7日内到期</span>` +
    `</div>`;
  rows.forEach((r, i) => {
    html += `<div class="st-plat-row">` +
      `<span class="st-plat-no">${i + 1}</span>` +
      `<span class="st-plat-slot">${chBadge(r.group)}</span>` +
      `<span class="st-plat-accts">${fmtCredits(r.accounts)}</span>` +
      stPlatNum("st-plat-credits", r.credits, "分") +
      stPlatNum("st-plat-in", r.credit_in) +
      stPlatOut(r) +
      stPlatNum("st-plat-expd", r.credit_expired) +
      stPlatTok(r.tokens) +
      stPlatNum("st-plat-exp", r.expire_today, "分") +
      stPlatNum("st-plat-exp", r.expire_tomorrow, "分") +
      stPlatNum("st-plat-exp", r.expire_7d, "分") +
      `</div>`;
  });
  // 合计行：与旧汇总横条同信息量——消耗列带「精确」小注（逐请求 usage 帧口径），
  // title 悬浮说明净消耗 = 差值花费 - 作废。
  const sumExact = Number(s.credit_out_exact) > 0 ? ` title="净消耗 ${fmtCredits(s.credit_used)}：差值扣除作废 ${fmtCredits(s.credit_expired)}；逐请求精确 ${fmtCreditS(s.credit_out_exact)}"` : "";
  html += `<div class="st-plat-row st-plat-sum-row">` +
    `<span class="st-plat-no"></span>` +
    `<span class="st-plat-slot">合计</span>` +
    `<span class="st-plat-accts">${fmtCredits(s.total_accounts)}</span>` +
    stPlatNum("st-plat-credits", s.total_credits, "分") +
    stPlatNum("st-plat-in", s.credit_in) +
    `<span class="st-plat-out"${sumExact}>${fmtCredits(s.credit_used)}${Number(s.credit_out_exact) > 0 ? ` <span class="st-plat-sub">(精 ${fmtCreditS(s.credit_out_exact)})</span>` : ""}</span>` +
    stPlatNum("st-plat-expd", s.credit_expired) +
    stPlatTok(s.tokens) +
    stPlatNum("st-plat-exp", s.expire_today, "分") +
    stPlatNum("st-plat-exp", s.expire_tomorrow, "分") +
    stPlatNum("st-plat-exp", s.expiring_7d, "分") +
    `</div>`;
  $("stPlat").innerHTML = html;
  fitPlatCols();
}

// fitPlatCols 平台表动态列宽：每行是独立 grid，固定 px 遇到大额数字会截断
// （合计行「(精 xxx.xx)」/积分上千/万）；也不能改 auto 列——各行独立解析会跨行错位。
// 渲染后实测每列所有行（含表头/合计）最宽 cell 的 scrollWidth，经容器 CSS 变量
// --plat-cols 统一应用。不可见时（tab 隐藏）scrollWidth 全为 0，跳过等切回时重测。
function fitPlatCols() {
  const el = $("stPlat");
  const rows = [...el.querySelectorAll(".st-plat-row")];
  if (!rows.length || !rows[0].offsetParent) return;
  // 测量「内容需要的宽度」：cell 是 overflow:hidden 的 flex 容器，scrollWidth 被
  // 当前列宽钳住（列宽 96px 永远量出 96px，死循环自洽）。改成临时把所有 cell
  // position:absolute + width:max-content：脱离 grid 流按内容自适应撑开，
  // offsetWidth 即真实需求；一次性进入测量态、统一读、再统一还原（避免逐 cell 反复重排）。
  const cells = [];
  for (const r of rows) {
    for (const c of r.children) {
      cells.push([c, c.style.position, c.style.width]);
      c.style.position = "absolute";
      c.style.width = "max-content";
    }
  }
  const max = [];
  rows.forEach((r) => {
    [...r.children].forEach((c, i) => {
      max[i] = Math.max(max[i] || 0, c.offsetWidth);
    });
  });
  for (const [c, p, w] of cells) { c.style.position = p; c.style.width = w; }
  // 首列(#)固定 28px；平台列 minmax(实测, 1fr)——吸收表格剩余空白（徽章左对齐，
  // 空白自然落在徽章右侧）；其余列固定为实测宽 +2px 余量。
  // 末列不用 1fr：总宽超出时 1fr 会被压到内容之下把数字剪掉；
  // 也不用 max-content：它不吸收空白，右侧会裸露一块「无主宽度」。
  const cols = max.map((w, i) => {
    if (i === 0) return "28px";
    if (i === 1) return `minmax(${w + 2}px, 1fr)`;
    return (w + 2) + "px";
  });
  el.style.setProperty("--plat-cols", cols.join(" "));
}

// 平台表数值单元格：0 值置灰「—」（避免满屏 0 淹没真正有数的列），颜色由列类自带
function stPlatNum(cls, amount, suffix) {
  amount = Number(amount) || 0;
  if (amount <= 0) return `<span class="${cls} st-plat-zero">—</span>`;
  return `<span class="${cls}">${fmtCredits(amount)}${suffix || ""}</span>`;
}
// 今日消耗单元格：以差值净消耗（credit_used）为主；逐请求精确积分（credit_exact）
// 是**并列的第二口径**，不是修正值。comate 这类「无余额端点」的渠道差值恒 0，
// 若只画差值整列恒「—」，用户会以为没用过（R130）。
// 两口径同时有值时并列展示（`120 (精 3.5)`），与合计行同一写法。
function stPlatOut(r) {
  const used = Number(r.credit_used) || 0;
  const exact = Number(r.credit_exact) || 0;
  if (used <= 0 && exact <= 0) return `<span class="st-plat-out st-plat-zero">—</span>`;
  if (exact > 0 && used <= 0) {
    return `<span class="st-plat-out" title="该渠道无余额端点：只能按每次回答的 usage.credits 逐请求累计（精确口径）">${fmtCreditS(exact)} <span class="st-plat-sub">(精)</span></span>`;
  }
  if (exact > 0) {
    return `<span class="st-plat-out" title="差值净消耗 ${fmtCredits(used)}；逐请求精确 ${fmtCreditS(exact)}">${fmtCredits(used)} <span class="st-plat-sub">(精 ${fmtCreditS(exact)})</span></span>`;
  }
  return `<span class="st-plat-out">${fmtCredits(used)}</span>`;
}
// Token 单元格：单位走 万/亿，0 同样置灰
function stPlatTok(amount) {
  amount = Number(amount) || 0;
  if (amount <= 0) return `<span class="st-plat-tokens st-plat-zero">—</span>`;
  return `<span class="st-plat-tokens">${fmtTokensFull(amount)}</span>`;
}

const ST_ROT_MARKS = ["①", "②", "③"];

// groupUnit 渠道的计量单位（""=积分 / "token"=Token 计数）：从 state.accounts 同渠道账号取，
// 保证与卡片、汇总条、费率页角标**同源**（单一来源仍是后端的 credits_unit）。
function groupUnit(group) {
  const a = (state.accounts || []).find((x) => (x.group || "workbuddy") === group);
  return a && a.credits_unit === "token" ? "token" : "";
}

// 使用中 / 接棒顺序：当前=粘性账号；接棒=最早到期优先推算的前 3
function renderRotation(rot) {
  if (!rot.length) { $("stRotation").innerHTML = ""; $("stRotation").className = "st-rotation"; return; }
  let html = `<div class="st-block-title">使用中 / 接棒顺序<span class="st-hint">当前=粘性账号 · 接棒=最早到期优先推算</span></div>`;
  for (const rv of rot) {
    // 单位随渠道切换：token 计量渠道（如 ZCode）显示 tokens，不再一律写「分」。
    const isTok = groupUnit(rv.group) === "token";
    const bal = (v) => (isTok ? `${fmtTokens(v)} tokens` : `${fmtCredits(v)}分`);
    const cur = rv.current
      ? `使用中 <b>${esc(rv.current.nickname)}</b>（粘性 ${esc(rv.current.sticky || "0")}，余额 ${bal(rv.current.credits)}）`
      : `<span class="st-rot-none">暂无使用记录</span>`;
    let nextHtml = "";
    (rv.next || []).forEach((n, j) => {
      nextHtml += `<span class="st-rot-next">${ST_ROT_MARKS[j]} ${esc(n.nickname)}` +
        `（${bal(n.credits)}${n.expiring > 0 ? "·临期" + bal(n.expiring) : ""}）</span>`;
    });
    html += `<div class="st-rot-row">${chBadge(rv.group)}` +
      `<span class="st-rot-cur">${cur}</span>` +
      (nextHtml ? `<span class="st-rot-nexts">${nextHtml}</span>` : "") + `</div>`;
  }
  $("stRotation").innerHTML = html;
  $("stRotation").className = "st-rotation st-block";
}

// fmtExpireAt 把上游 ExpireAt 渲染成**完整标准时间**「YYYY-MM-DD HH:MM:SS」。
//
// 为什么需要：后端下发的是 RFC3339（`2026-10-20T00:00:00+08:00`），直接显示
// 又长又被列宽截断（用户实测看不到秒）；纯日期粒度（`2026-10-19`，loomy 之外的
// 少数渠道仍可能给）则补成「该日 23:59:59」——它的语义是「该日全天可用」，
// 补 00:00:00 会误导成「当天零点就没了」。
// 时区固定按 UTC+8 展示（与后端 expireLoc 一致），不依赖浏览器本地时区。
function fmtExpireAt(s) {
  if (!s) return "—";
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(s);
  if (m) return `${s} 23:59:59`; // 纯日期：该日全天可用
  const t = Date.parse(s);
  if (Number.isNaN(t)) return s; // 解析不了就原样显示，不吞信息
  const d = new Date(t + 8 * 3600 * 1000); // 转成 UTC+8 墙钟后按 UTC 读数
  const p = (n) => String(n).padStart(2, "0");
  return `${d.getUTCFullYear()}-${p(d.getUTCMonth() + 1)}-${p(d.getUTCDate())} ` +
    `${p(d.getUTCHours())}:${p(d.getUTCMinutes())}:${p(d.getUTCSeconds())}`;
}

// 最近临期：到期日升序；risk=按今日速度花不完 → 给预计作废量（额度−外推消耗）
//
// 额度格三件事必须分开（2026-11-05 修）：额度 / 今日花费 / 作废。
// 旧文案「已耗 today_out」是余额差值，把到期作废也算成消耗，于是出现
// 「300分 · 已耗 300 · 预计作废 264分」——都花完了还能作废一半，自相矛盾。
// 现在：today_spent = 余额下降差值扣今日已作废（估算值），today_expired = 账本已作废；
// 两条链路无法逐笔对齐，预测只按估算花费速度外推。
function renderExpiry(ex) {
  if (!ex.length) { $("stExpiry").innerHTML = ""; $("stExpiry").className = "st-expiry"; return; }
  let html = `<div class="st-block-title">最近临期<span class="st-hint">按剩余时长升序 · ${ex.length} 个账号</span></div>` +
    `<div class="st-scroll st-ex-scroll">` +
    `<div class="st-ex-row st-ex-head">` +
    `<span class="st-ex-tag">#</span>` +
    `<span class="st-ex-plat-slot">平台</span>` +
    `<span class="st-ex-name">账号</span>` +
    `<span class="st-ex-date">到期时刻</span>` +
    `<span class="st-ex-days">剩余</span>` +
    `<span class="st-ex-amt" title="额度 = 本行这批包（同一到期日）的待作废额度；花费 ≈ max(0, 今日余额下降差值 − 今日已作废)，发放与作废相抵时可能低估；今日已废 = 该账号今天已经清零的全部包，不一定是本行这批；到期前还会废 = 按今日估算花费速度外推、本行这批到期前花不完的量（观测不足时按全废计）。三者口径不同，不必相加相等">额度 · 今日花费</span>` +
    `</div>`;
  ex.forEach((r, i) => {
    // 剩余时长优先用后端下发的精确小时数（hours_left），退回自然日文案兜底。
    // 精确到 0.1h 才能表达「今晚 5.7 小时后就没」，这是本轮改动的核心诉求。
    const h = Number(r.hours_left);
    const dayTxt = Number.isFinite(h) && h > 0
      ? (h < 1 ? `${Math.round(h * 60)} 分钟后` : `${h.toFixed(1)} 小时后`)
      : (r.days_left <= 0 ? "今日到期" : (r.days_left === 1 ? "明日到期" : `${r.days_left} 天后到期`));
    // 今日花费是估算值；老后端无此字段时退回差值，不至空白。
    const spent = r.today_spent != null && Number.isFinite(Number(r.today_spent)) ? Number(r.today_spent) : Number(r.today_out);
    const expired = Number(r.today_expired) || 0;
    // 「今日已废」与「到期前还会废」必须带批次限定词：二者是**不同的包**——
    // 前者是账号今天已经清零的（往往是凌晨那批），后者是本行这批到期前的预估。
    // 不加限定会被读成「废了两次」（实测用户观感）。
    const expiredTxt = expired > 0 ? ` · 今日已废 ${fmtCredits(expired)}` : "";
    // 预计作废：burn_forecast<0 表示观测不足、无法外推，此时按「全部额度都会作废」
    // 展示（与后端 Risk 判定同口径），不能显示「作废 -1 分」这种反数。
    const burn = r.risk
      ? ` · 到期前还会废 ${fmtCredits(r.burn_forecast < 0 ? r.amount : r.amount - r.burn_forecast)}分`
      : "";
    // 配色按**紧迫度**（后端 urgency），不按 risk：
    //   今天到期 → 红（st-risk）；明天到期 → 黄（st-warn）；更远 → 不上色。
    // 此前用 risk 上色，7 天内的行全飘红（135 小时后到期的也红），一片警示等于没有警示。
    // 「到期前还会废」文字仍只跟 risk 走：那是数据结论，与颜色分档独立。
    const urg = r.urgency === "today" ? " st-risk"
      : (r.urgency === "tomorrow" ? " st-warn" : "");
    html += `<div class="st-ex-row${urg}">` +
      `<span class="st-ex-tag">${i + 1}</span>` +
      `<span class="st-ex-plat-slot">${chBadge(r.group)}</span>` +
      `<span class="st-ex-name" title="${esc(r.uid)}">${esc(r.nickname || r.uid)}</span>` +
      `<span class="st-ex-date">${esc(fmtExpireAt(r.expire_at))}</span>` +
      `<span class="st-ex-days">${esc(dayTxt)}</span>` +
      `<span class="st-ex-amt" title="${esc(`${fmtCredits(r.amount)}分 · 花费 ${fmtCredits(spent)}${expiredTxt.replace(/<[^>]*>/g, "")}${burn.replace(/<[^>]*>/g, "")}`)}">${fmtCredits(r.amount)}分 · 花费 ${fmtCredits(spent)}${expiredTxt}${burn}</span>` +
      `</div>`;
  });
  html += `</div>`;
  $("stExpiry").innerHTML = html;
  $("stExpiry").className = "st-expiry st-block";
}

// 模型消耗（今日，按积分降序）：Trae 系积分加「≈」（分摊估算），平均速度=成功请求实测均值
function renderModels(models) {
  let mh = `<tr><th>#</th><th>模型</th><th>次数</th><th>Token</th><th>缓存</th><th>积分</th>` +
    `<th title="最近 60 秒滑动窗口速率：窗口内投递 token 合计 ÷ 60（按秒分桶，反映当前实际吐出速度，不是单请求平均）；TTFB = 首字节耗时算术平均">当前速度</th></tr>`;
  models.forEach((m, j) => {
    const isTrae = isTraeChannel(m.model);
    let creditCell;
    if (m.credit > 0) {
      creditCell = isTrae
        ? `<span title="TraeWork 上游不下发单次积分：按该渠道今日真实消耗（余额差值）与 token 占比分摊，为估算值">≈${fmtCreditS(m.credit)}</span>`
        : fmtCreditS(m.credit);
    } else {
      creditCell = isTrae
        ? `<span title="TraeWork 无单次精确积分，按渠道真实消耗分摊；暂无余额差值消耗">—</span>`
        : fmtCreditS(m.credit);
    }
    const tps = Number(m.tok_per_sec) || 0;
    const ttfb = Number(m.avg_ttfb_ms) || 0;
    const parts = [];
    if (tps > 0) parts.push(fmtPct(tps) + " tok/s");
    if (ttfb > 0) parts.push(fmtCredits(ttfb) + "ms");
    const win = Number(m.tput_window_sec) || 60;
    const perfCell = parts.length
      ? `<span title="最近 ${win} 秒窗口 · TTFB 样本 ${fmtCredits(m.perf_samples)} 次">${parts.join(" · ")}</span>`
      : `<span class="muted" title="最近 ${win} 秒内无流式投递">—</span>`;
    mh += `<tr><td class="st-idx">${j + 1}</td>` +
      `<td class="st-mono" title="${esc(m.model)}">${esc(m.model)}</td>` +
      `<td>${fmtCredits(m.reqs)}</td><td>${fmtTokensFull(m.tokens)}</td>` +
      `<td class="st-mono">${cacheCell(m)}</td>` +
      `<td>${creditCell}</td>` +
      `<td class="st-mono">${perfCell}</td></tr>`;
  });
  $("stModels").innerHTML = models.length ? mh : `<tr><td class="st-empty" colspan="7">今日暂无消耗</td></tr>`;
}

// 请求日志：降序渲染（最新在最上）；tok/s = 端到端（token ÷ 总耗时），0/空给「—」
function renderLogs(rows) {
  let h = `<tr><th>#</th><th>时间</th><th>模型</th><th>模式</th><th>状态</th><th>TTFB</th><th>tok</th><th title="本次请求端到端速率：completion token ÷ 总耗时（含排队与首字节）">tok/s</th><th>total</th><th>积分</th></tr>`;
  for (let i = rows.length - 1; i >= 0; i--) {
    const r = rows[i];
    const status = r.status < 400 ? String(r.status) : `<span class="st-bad">${r.status}</span>`;
    const tps = r.tok_per_sec > 0 ? fmtPct(r.tok_per_sec) : "—";
    h += `<tr><td>${fmtCredits(r.seq)}</td><td class="st-mono">${esc(r.time)}</td><td class="st-mono">${esc(r.model)}</td>` +
      `<td>${esc(r.mode)}</td><td>${status}</td><td>${fmtCredits(r.ttfb_ms)}ms</td><td>${fmtCredits(r.tok)}</td><td>${tps}</td>` +
      `<td>${r.total_sec ? r.total_sec.toFixed(1) + "s" : "—"}</td><td>${r.credit > 0 ? fmtCreditS(r.credit) : "—"}</td></tr>`;
  }
  $("stLogs").innerHTML = rows.length ? h : `<tr><td class="st-empty">暂无请求</td></tr>`;
}

// ---------- 降级记录（原模型无可用账号切备胎的事件流；无事件整块隐藏） ----------
// fmtFbDur 秒数 → 紧凑文案（"42 秒" / "3 分 12 秒" / "1 时 02 分"）
function fmtFbDur(sec) {
  sec = Math.max(0, Math.floor(sec));
  if (sec < 60) return sec + " 秒";
  const m = Math.floor(sec / 60), s = sec % 60;
  if (m < 60) return m + " 分 " + s + " 秒";
  return Math.floor(m / 60) + " 时 " + String(m % 60).padStart(2, "0") + " 分";
}

function renderFallbacks(evs) {
  const block = $("stFbBlock");
  block.hidden = false; // 常显：让用户随时知道有这个区块；无事件显示占位行
  const $t = $("stFbs");
  if (!evs.length) {
    $t.innerHTML = `<tr><td class="st-empty">暂无降级记录——原模型无可用账号切备胎时这里会出现事件（降级/恢复时刻与持续时长）</td></tr>`;
    return;
  }
  let h = `<tr><th>#</th><th>降级时间</th><th>原模型</th><th></th><th>备胎</th><th>恢复</th><th>持续</th></tr>`;
  evs.forEach((e, i) => {
    h += `<tr class="${e.active ? "fb-active" : ""}">` +
      `<td>${i + 1}</td>` +
      `<td class="st-mono">${esc(e.at)}</td>` +
      `<td class="st-mono" title="${esc(e.from)}">${esc(e.from)}</td>` +
      `<td class="fb-arrow">→</td>` +
      `<td class="st-mono" title="${esc(e.to)}">${esc(e.to)}</td>` +
      (e.active
        ? `<td><span class="fb-live">● 降级中</span></td><td><span class="fb-live" data-fb-epoch="${e.at_unix}"></span></td>`
        : `<td class="st-mono">${esc(e.recovered || "—")}</td><td>${fmtFbDur(e.dur_sec)}</td>`) +
      `</tr>`;
  });
  $("stFbs").innerHTML = h;
}

// 进行中事件的「持续」每秒重算（只改文本不重渲染；元素不存在时空转，开销可忽略）
setInterval(() => {
  document.querySelectorAll("[data-fb-epoch]").forEach((el) => {
    el.textContent = "已 " + fmtFbDur((Date.now() - Number(el.dataset.fbEpoch) * 1000) / 1000);
  });
}, 1000);

// 冷却卡片的「剩 X 时 X 分」每 30 秒重算：卡片只在 loadState 事件时重渲染，
// 不定时刷新会让倒计时停在渲染时刻的值，静止几小时后反而误导。
setInterval(() => {
  document.querySelectorAll("[data-until-ts]").forEach((el) => {
    el.textContent = `（${fmtLeft(Number(el.dataset.untilTs))}）`;
  });
}, 30000);

// 异常账号（三级：disabled 已停用 / cool 整号冷却 / err 错误累计；无异常整块隐藏）
const ABNORMAL_META = {
  disabled: { cls: "st-ab-disabled", tag: "已停用", tip: "账号被上游停用（如登录态失效），需人工处理" },
  cool: { cls: "st-ab-cool", tag: "整号冷却", tip: "账号整体进入冷却（限流/余额不足/账号故障），解冻前不可用" },
  err: { cls: "st-ab-err", tag: "错误累计", tip: "连续错误累计中，达阈值将触发冷却" },
};

function renderAbnormal(rows) {
  if (!rows.length) { $("stAbnormal").innerHTML = ""; $("stAbnormal").className = "st-abnormal"; return; }
  const counts = { disabled: 0, cool: 0, err: 0 };
  rows.forEach((r) => { if (counts[r.level] != null) counts[r.level]++; });
  // 摘要徽章只显示存在的级别（顺序固定：停用→整号冷却→错误累计）
  let sumHtml = "";
  ["disabled", "cool", "err"].forEach((lv) => {
    if (counts[lv] > 0) {
      sumHtml += `<span class="st-ab-sum ${ABNORMAL_META[lv].cls}" title="${esc(ABNORMAL_META[lv].tip)}">` +
        `${ABNORMAL_META[lv].tag} ${counts[lv]}</span>`;
    }
  });
  let html = `<div class="st-block-title">异常账号<span class="st-hint">限流 / 冻结 / 亚健康 · 共 ${rows.length} 个</span>` +
    `<span class="st-ab-sums">${sumHtml}</span></div>` +
    `<div class="st-scroll st-ab-scroll">` +
    `<div class="st-ab-row st-ab-head">` +
    `<span class="st-ab-idx">#</span>` +
    `<span class="st-ab-tag-slot">状态</span>` +
    `<span class="st-ab-plat-slot">平台</span>` +
    `<span class="st-ab-name">账号</span>` +
    `<span class="st-ab-reason">原因</span>` +
    `<span class="st-ab-until">解冻</span>` +
    `<span class="st-ab-credit">余额</span>` +
    `</div>`;
  rows.forEach((r, i) => {
    const meta = ABNORMAL_META[r.level] || ABNORMAL_META.err;
    let reason = r.reason || meta.tag;
    if (r.level === "err" && r.err_count) reason = `连续错误 ${fmtCredits(r.err_count)} 次`;
    html += `<div class="st-ab-row ${meta.cls}">` +
      `<span class="st-ab-idx">${i + 1}</span>` +
      `<span class="st-ab-tag-slot"><span class="st-ab-tag" title="${esc(meta.tip)}">${meta.tag}</span></span>` +
      `<span class="st-ab-plat-slot">${chBadge(r.group)}</span>` +
      `<span class="st-ab-name" title="${esc(r.uid)}">${esc(r.nickname || r.uid)}</span>` +
      `<span class="st-ab-reason" title="${esc(reason)}">${esc(reason)}</span>` +
      `<span class="st-ab-until">${r.until ? esc(r.until) : "—"}</span>` +
      `<span class="st-ab-credit">${r.credits > 0 ? fmtCredits(r.credits) + "分" : "—"}</span>` +
      `</div>`;
  });
  html += `</div>`;
  $("stAbnormal").innerHTML = html;
  $("stAbnormal").className = "st-abnormal st-block";
}

// 运行日志（app.log 尾部）：级别判定顺序有讲究——
// ① code=9074/ok=false 先标红（「签到完成」话术里装的业务失败，先判会被误放行为 info）；
// ② 已签到 是良性重复签到，不标红；③ 汇总成功行（含 failed=N）仍按成功放行。
function appLogLevel(text) {
  if (/code=9074|ok=false/.test(text)) return "err";
  if (/完成|成功|ok=true|已签到/.test(text)) return "info";
  if (/PANIC|FATAL|失败|错误|无效|Error|failed/.test(text)) return "err";
  if (/warn|WARN|警告/.test(text)) return "warn";
  return "info";
}

let applogFirst = true;
function renderAppLog(lines) {
  // 用户上翻阅读时不打扰；贴底（或首帧）才自动吸底
  const box = $("stApplog");
  const pinned = applogFirst || box.scrollTop + box.clientHeight >= box.scrollHeight - 24;
  applogFirst = false;
  let html = "";
  const start = Math.max(0, lines.length - APPLOG_MAX_LINES);
  for (let i = start; i < lines.length; i++) {
    const line = lines[i];
    if (!line) continue;
    // Go log 前缀 "2026/09/22 15:04:05.123456 " → 展示 MM-DD HH:MM:SS
    const m = line.match(/^(\d{4}\/\d{2}\/\d{2} \d{2}:\d{2}:\d{2}(?:\.\d+)?)\s(.*)$/);
    const cls = `st-logline st-log-${appLogLevel(line)}`;
    if (m) {
      html += `<div class="${cls}"><span class="st-log-time">${esc(m[1].slice(5, 19))}</span>${esc(m[2])}</div>`;
    } else {
      html += `<div class="${cls}">${esc(line)}</div>`;
    }
  }
  box.innerHTML = html || `<div class="st-empty">暂无日志</div>`;
  if (pinned) box.scrollTop = box.scrollHeight;
}

// 里程碑 toast：浏览器通知优先，降级面板 toast（复用上游 #toast）；localStorage 按 id 去重
function statsToastSeen() {
  try { return JSON.parse(localStorage.getItem(TOAST_SEEN_KEY) || "[]"); } catch (e) { return []; }
}
function statsToastMark(id) {
  const ids = statsToastSeen();
  ids.push(id);
  try { localStorage.setItem(TOAST_SEEN_KEY, JSON.stringify(ids.slice(-200))); } catch (e) { /* 忽略 */ }
}
function handleToasts(list) {
  let seen = {};
  try { statsToastSeen().forEach((x) => { seen[x] = 1; }); } catch (e) { seen = {}; }
  for (const t of list) {
    if (seen[t.id]) continue;
    showStatsNotification(t.title, t.body);
    statsToastMark(t.id);
  }
}
function showStatsNotification(title, body) {
  try {
    if ("Notification" in window) {
      if (Notification.permission === "granted") {
        new Notification(title, { body });
        return;
      }
      if (Notification.permission === "default") Notification.requestPermission();
    }
  } catch (e) { /* 降级面板提示 */ }
  toast(`${title}：${body}`);
}

