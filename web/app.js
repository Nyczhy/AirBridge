'use strict';
const $ = (s) => document.querySelector(s);
const { icon, move, enter, number } = controls;
const compact = matchMedia('(max-width:50rem)');
const decimal = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 1 });
const pad = (n) => String(n).padStart(2, '0');
const timestamp = (time) => {
  if (!time) return '暂无';
  const d = new Date(time);
  return (
    d.getFullYear() +
    '-' +
    pad(d.getMonth() + 1) +
    '-' +
    pad(d.getDate()) +
    ' ' +
    pad(d.getHours()) +
    ':' +
    pad(d.getMinutes())
  );
};
const esc = (str) => String(str).replace(/[&<>"']/g, (c) => '&#' + c.charCodeAt(0) + ';');
const bytes = (n) => {
  if (!Number.isFinite(n)) return '暂无';
  const i = Math.max(0, Math.min(4, Math.floor(Math.log2(n || 1) / 10)));
  return decimal.format(n / 1024 ** i) + ' ' + ['B', 'KB', 'MB', 'GB', 'TB'][i];
};
const duration = (n) => {
  const seconds = Math.max(0, Math.ceil(n));
  return [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60].map(pad).join(':');
};
const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const local = location.hostname === '127.0.0.1';
const desktopApp = local && window.airBridgeDesktop === true;
const ua = navigator.userAgent;
const kind =
  /iPad/.test(ua) || (/Macintosh/.test(ua) && navigator.maxTouchPoints > 1)
    ? 'tablet'
    : /iPhone|Android|Mobile/.test(ua)
      ? 'phone'
      : 'desktop';
const hint = 'iOS 请保持页面在前台，下载后可在「文件」中查看。';
let state,
  selected,
  filter = 'all',
  mode = 'file',
  toastTimer,
  revision = 0,
  until = 0,
  resumeID;
const tasks = new Map();
document
  .querySelectorAll('[data-icon]')
  .forEach((el) => el.insertAdjacentHTML('afterbegin', icon(el.dataset.icon)));
function dark(on) {
  document.documentElement.classList.toggle('dark', on);
  $('#theme').setAttribute('aria-pressed', String(on));
  $('#theme').innerHTML = icon(on ? 'sun' : 'moon');
}
let preference;
try {
  preference = localStorage.theme;
} catch {}
dark(preference ? preference === 'dark' : matchMedia('(prefers-color-scheme: dark)').matches);
$('#theme').onclick = () => {
  dark(!document.documentElement.classList.contains('dark'));
  try {
    localStorage.theme = document.documentElement.classList.contains('dark') ? 'dark' : 'light';
  } catch {}
};
function toast(msg, symbol = 'warn') {
  clearTimeout(toastTimer);
  const el = $('#toast');
  ($('#modal').open ? $('#modal') : document.body).append(el);
  el.innerHTML = icon(symbol) + '<span>' + esc(msg) + '</span>';
  el.hidden = false;
  toastTimer = setTimeout(() => (el.hidden = true), 3800);
}
function popup(title, body, center = false) {
  $('#title').textContent = title;
  $('#body').className = center ? 'center' : '';
  $('#body').innerHTML = body;
  const dlg = $('#modal');
  if (!dlg.open) dlg.showModal();
  dlg.scrollTop = 0;
  enter(dlg);
}
const closeDialog = () => $('#modal').close();
$('#close').onclick = closeDialog;
$('#modal').onclick = (e) => {
  if (e.target === $('#modal')) {
    const r = e.target.getBoundingClientRect();
    if (e.clientX < r.left || e.clientY < r.top || e.clientX > r.right || e.clientY > r.bottom)
      closeDialog();
  }
};
async function api(path, method = 'GET', body, format = 'json') {
  let res;
  const ctrl = new AbortController(),
    timer = setTimeout(() => ctrl.abort(), 18000);
  try {
    res = await fetch('/api/' + path, {
      method,
      headers: { 'X-AirBridge': '1', 'Content-Type': 'application/json' },
      body: body ? JSON.stringify(body) : undefined,
      signal: ctrl.signal,
    });
    if (!res.ok) {
      const message = (await res.json().catch(() => null))?.error || '请求失败';
      if (res.status === 401) loginScreen();
      throw Object.assign(new Error(message), { status: res.status });
    }
    return await (format === 'blob' ? res.blob() : res.json());
  } catch (e) {
    if (!e.status) throw new Error('连接中断，请检查电脑服务和局域网');
    throw e;
  } finally {
    clearTimeout(timer);
  }
}
function loginScreen() {
  state = null;
  revision++;
  for (const task of tasks.values()) {
    task.paused = true;
    task.xhr?.abort();
  }
  tasks.clear();
  selected = undefined;
  for (const selector of ['#body', '#queue', '#log', '#connections', '#self'])
    $(selector).replaceChildren();
  delete $('#connections').dataset.key;
  $('#modal').close();
  if (qrURL) {
    URL.revokeObjectURL(qrURL);
    qrURL = null;
  }

  $('main').hidden = true;
  $('main').dataset.tab = 'send';
  selectButton($('nav'), $('nav [data-tab=send]'), 'aria-current');
  $('#message').value = '';
  $('#message').oninput();
  $('#network').hidden = $('#settings').hidden = true;
  $('#login').hidden = false;
  $('#loginForm').hidden = local;
  $('#login h1').textContent = local ? '打开本机管理页' : '连接到电脑';
  $('#login p').textContent = local
    ? desktopApp ? '请关闭随传窗口，然后双击桌面图标重新打开。' : '请重新打开启动窗口中的 Host only 私人链接。'
    : '在电脑上点击「配对设备」，获取一次性配对码';
  $('#loginTip').textContent = local
    ? desktopApp ? '请从「配对设备」连接手机。' : '请勿把私人链接发给其他设备。'
    : location.protocol === 'https:'
      ? 'HTTPS 局域网连接'
      : 'HTTP 未加密，仅在可信局域网使用';
}
$('#nickname').value =
  kind === 'tablet'
    ? 'iPad'
    : /iPhone/.test(ua)
      ? 'iPhone'
      : kind === 'phone'
        ? /Android/.test(ua)
          ? 'Android 手机'
          : '移动设备'
        : /Macintosh/.test(ua)
          ? 'Mac'
          : '我的电脑';
$('#loginForm').onsubmit = async (e) => {
  e.preventDefault();
  const button = $('#loginForm button');
  button.disabled = true;
  try {
    await api('login', 'POST', { kind, name: $('#nickname').value, code: $('#pin').value });
    $('#pin').value = '';
    await sync();
  } catch (err) {
    toast(err.message);
  } finally {
    button.disabled = false;
  }
};
function live(online) {
  const label = online ? '局域网在线' : '正在重连',
    network = $('#network');
  if (network.title === label) return;
  network.title = label;
  network.innerHTML = icon(online ? 'wifi' : 'disconnected') + '<span>' + label + '</span>';
  if (!online) toast('连接已中断，正在尝试重连');
}
async function sync() {
  const version = ++revision;
  try {
    const next = await api('state');
    if (version !== revision) return;
    live(true);
    const oldCode = state?.code;
    const changed = JSON.stringify(next) !== JSON.stringify(state);
    // A cancelled transfer or revoked session must also release the File in this tab.
    for (const [key, task] of tasks) {
      if (next.items.some((t) => t.id === key && t.status === 'cancelled')) {
        task.paused = true;
        task.xhr?.abort();
        tasks.delete(key);
      }
    }
    observeProgress(next.items);
    state = next;
    until = Date.now() + (state.ttl || 0) * 1000;
    if (changed) render();
    else if (rates.size) renderRows(true);
    if (
      $('#pairCode') &&
      oldCode &&
      !next.code &&
      next.devices.length > Number($('#pairCode').dataset.count)
    ) {
      closeDialog();
      toast('配对成功，设备已连接', 'done');
    }
  } catch (err) {
    if (err.status !== 401) {
      live(false);
      if (!state) loginScreen();
    }
  }
}
const current = () => state.devices.find((d) => d.id === selected);

function deviceButton(d) {
  const desc = (d.online ? '在线' : '离线') + ' · ' + (d.id === 'host' ? '主机' : d.id.slice(-6));
  return (
    '<button class="peer" data-peer="' +
    d.id +
    '"><span class="hardware">' +
    icon(d.kind) +
    '</span><span class="grow"><strong>' +
    esc(d.name) +
    '</strong><small>' +
    icon(d.online ? 'wifi' : 'disconnected') +
    desc +
    '</small></span>' +
    icon('right') +
    '</button>'
  );
}

async function getQR() {
  if (!qrURL) qrURL = URL.createObjectURL(await api('qr', 'GET', null, 'blob'));
  return qrURL;
}
function render() {
  const initial = $('main').hidden;
  $('#login').hidden = true;
  $('main').hidden = $('#settings').hidden = $('#network').hidden = false;
  const { me, devices, address } = state;
  if (selected === undefined && devices.length === 1) selected = devices[0].id;
  // An existing target must never silently switch to a different device.
  if (selected && !current()) selected = null;
  if (!devices.length) selected = undefined;
  $('#add').hidden = !local;
  if (initial) {
    const art =
      me.kind === 'desktop'
        ? '<img src="/computer.svg" alt="">'
        : '<span class="portable ' + me.kind + '"><img src="/mark.svg" alt=""></span>';
    $('#self').innerHTML =
      art +
      '<h3><span>' +
      esc(me.name) +
      '</span><span class="badge">本机</span></h3>' +
      '<button id="address" title="复制局域网地址">' +
      esc(address.split('//')[1]) +
      icon('copy') +
      '</button>';
    $('#address').onclick = () => copy(address, '局域网地址');
    const secure = address.startsWith('https');
    const note =
      icon(secure ? 'lock' : 'warn') +
      '<span>' +
      (secure ? '局域网 HTTPS 连接' : 'HTTP 未加密，请仅在可信局域网使用') +
      '</span>';
    $('footer').innerHTML = $('.transportNote').innerHTML = note;
    $('.storage').hidden = !local;
    enter($('main'));
  }
  if (local) {
    $('#usage').max = state.quota;
    $('#usage').value = state.used;
    $('#storageLabel').textContent = '已用及预留 ' + bytes(state.used) + ' / ' + bytes(state.quota);
  }
  const deviceKey = JSON.stringify(devices);
  if ($('#connections').dataset.key !== deviceKey) {
    $('#connections').dataset.key = deviceKey;
    if (devices.length) {
      $('#connections').innerHTML =
        '<div class="sub flex">已配对设备 <span class="count">' +
        devices.length +
        '</span></div><div id="deviceList">' +
        devices.map(deviceButton).join('') +
        '</div>';
    } else if (local) {
      $('#connections').innerHTML =
        '<button class="peer connect" id="emptyConnect"><img id="inlineQR" alt="局域网地址二维码" hidden><span class="grow"><strong>扫码连接</strong><small>手机扫码后，点此获取配对码。</small></span>' +
        icon('right') +
        '</button>';
      $('#emptyConnect').onclick = pair;
      const image = $('#inlineQR');
      getQR()
        .then((url) => {
          image.src = url;
          image.hidden = false;
        })
        .catch(() => {
          image.hidden = true;
        });
    }
  }
  const d = current();
  const suffix =
    d && devices.filter((peer) => peer.name === d.name).length > 1 ? ' · ' + d.id.slice(-6) : '';
  $('#target').innerHTML =
    (d
      ? icon(d.kind) +
        '<strong>' +
        esc(d.name) +
        suffix +
        '</strong>' +
        (d.online ? '' : '<small>离线</small>')
      : '选择接收设备') + icon('down');
  renderRows();
}
$('#manage').onclick = () => $('#settings').click();
function showDevice(d) {
  const actions =
    '<button class="primary" id="pick">发送给此设备</button>' +
    (local ? '<button class="secondary danger" id="revoke">撤销配对</button>' : '');
  popup(
    '设备详情',
    '<h3>' +
      esc(d.name) +
      '</h3><p>' +
      (d.online ? '在线' : '离线，内容将保存在主机上') +
      ' · ' +
      (local ? d.id : '主机') +
      '</p>' +
      actions,
  );
  $('#pick').onclick = () => {
    selected = d.id;
    closeDialog();
    render();
    if (compact.matches) showTab('send');
  };
  if (local)
    $('#revoke').onclick = () =>
      confirmAction(
        '撤销配对',
        '将中止该设备未完成的传输，并禁止它继续访问。已完成的内容仍保留在主机。',
        '撤销配对',
        () => api('devices/' + d.id, 'DELETE'),
      );
}
$('#connections').onclick = (e) => {
  const id = e.target.closest('[data-peer]')?.dataset.peer;
  if (id) showDevice(state.devices.find((d) => d.id === id));
};
$('#target').onclick = () => {
  if (!state.devices.length) return pair();
  popup(
    '发送至',
    state.devices.map(deviceButton).join('') +
      (local ? '<button class="secondary" id="newDevice">配对新设备</button>' : ''),
  );
  document.querySelectorAll('#body .peer').forEach(
    (btn) =>
      (btn.onclick = () => {
        selected = btn.dataset.peer;
        closeDialog();
        render();
      }),
  );
  if ($('#newDevice')) $('#newDevice').onclick = pair;
};
function confirmAction(title, note, label, action) {
  popup(
    title,
    '<p>' + esc(note) + '</p><button class="secondary danger" id="confirm">' + esc(label) + '</button>',
  );
  $('#confirm').onclick = async (e) => {
    e.currentTarget.disabled = true;
    try {
      await action();
      closeDialog();
    } catch (err) {
      toast(err.message);
      if ($('#confirm')) $('#confirm').disabled = false;
    }
    await sync();
  };
}
let qrURL;
async function pair() {
  if (!local) return;
  try {
    if (!state.code) {
      await api('code', 'POST');
      await sync();
    }
    await getQR();
    popup(
      '配对设备',
      '<p>请用手机系统相机扫码，或在浏览器输入完整地址</p><img class="qr" src="' +
        qrURL +
        '" alt="局域网访问二维码"><button class="soft" id="share">' +
        esc(state.address) +
        icon('copy') +
        '</button><p>在新设备上输入一次性配对码</p><div class="code" id="pairCode" data-count="' +
        state.devices.length +
        '"></div><div id="ttl"><span></span> <span></span></div><button class="soft" id="renew">换一个配对码</button><small id="lanCheck" role="status"></small>',
      true,
    );
    $('#share').onclick = () => copy(state.address, '局域网地址');
    $('#renew').onclick = async () => {
      try {
        await api('code', 'POST');
        await sync();
        tick();
      } catch (e) {
        toast(e.message);
      }
    };
    tick();
  } catch (e) {
    toast(e.message);
  }
}
function tick() {
  if (!$('#pairCode') || !state) return;
  const left = Math.max(0, Math.ceil((until - Date.now()) / 1000));
  const valid = left && state.code;
  const info = !valid ? '' : state.lanPageSeen
    ? '本次配对码生成后，已收到局域网页请求。'
    : desktopApp
      ? '尚未收到局域网页请求。若扫码一直等待，请关闭随传，从开始菜单打开「AirBridge 选择网卡」。'
      : '本次配对码生成后，尚未收到局域网页请求。若扫码一直等待，请用 Connect-AirBridge.cmd 选择网卡，检查专用网络防火墙和 Wi-Fi 隔离。';
  if ($('#lanCheck').textContent !== info) $('#lanCheck').textContent=info;
  $('#pairCode').textContent = valid ? state.code : '已过期';
  number($('#ttl span'), valid ? duration(left) : '');
  $('#ttl span:last-child').textContent = valid ? '后失效 · 仅可使用一次' : '请更换配对码';
}
$('#add').onclick = pair;
$('#settings').onclick = () => {
  const secure = state.address.startsWith('https');
  popup(
    '设置',
    (local
      ? '<label>接收目录<input id="dir" value="' +
        esc(state.dir) +
        '"></label><p>仅影响之后的传输。历史文件保留在原目录。<br>已用及预留 ' +
        bytes(state.used) +
        ' / ' +
        bytes(state.quota) +
        '</p><button class="primary" id="saveDir">保存目录</button>'
      : '<p>' + hint + ' 剪贴板不可用时，请长按并手动复制。</p>') +
      '<p>访问地址　' +
      esc(state.address) +
      '<br>' +
      (secure ? '局域网使用 HTTPS。' : 'HTTP 未加密，请仅在可信局域网内传输。') +
      ' 文件与文本保存在主机，清理前请先另存重要内容。</p>' +
      (desktopApp ? '<p>最小化可保持连接，关闭窗口将停止服务。切换网卡请先退出，再从开始菜单打开「AirBridge 选择网卡」。</p>' : '') +
      '<small>AirBridge 随传 · 1.2.0</small>',
  );
  if (local)
    $('#saveDir').onclick = async () => {
      try {
        await api('directory', 'POST', { dir: $('#dir').value });
        closeDialog();
        toast('接收目录已更新', 'done');
        await sync();
      } catch (e) {
        toast(e.message);
      }
    };
};
async function copy(content, title, manual = false) {
  if (!manual && navigator.clipboard && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(content);
      toast('已复制到剪贴板', 'done');
      return;
    } catch {}
  }
  popup(
    title,
    '<textarea readonly id="copyArea" aria-label="可复制内容"></textarea><p>长按或按 Ctrl+C 手动复制。</p><button class="primary" id="copyNow">复制</button>',
  );
  const field = $('#copyArea');
  field.value = content;
  field.focus();
  field.select();
  $('#copyNow').onclick = async () => {
    field.focus();
    field.select();
    field.setSelectionRange(0, field.value.length);
    try {
      if (navigator.clipboard && window.isSecureContext) await navigator.clipboard.writeText(content);
      else if (!document.execCommand('copy')) throw Error();
      toast('已复制到剪贴板', 'done');
    } catch {
      toast('请长按选中文字并复制');
    }
  };
}
// Reuse the same sliding selection for the compact tab bar and segmented controls.
function selectButton(group, active, attr = 'aria-pressed') {
  const old = group.querySelector('.selection')?.getBoundingClientRect();
  for (const button of group.querySelectorAll('button')) {
    if (attr === 'aria-current') {
      if (button === active) button.setAttribute(attr, 'page');
      else button.removeAttribute(attr);
    } else button.setAttribute(attr, String(button === active));
  }
  const chip = group.querySelector('.selection') || document.createElement('span');
  chip.className = 'selection';
  chip.setAttribute('aria-hidden', 'true');
  active.append(chip);
  const now = chip.getBoundingClientRect();
  if (old?.width && now.width) move(chip, old.left - now.left, 0);
}
for (const group of document.querySelectorAll('.switch'))
  selectButton(group, group.querySelector('button'));
selectButton($('nav'), $('nav button'), 'aria-current');
function showTab(tab) {
  if (!compact.matches) return;
  $('main').dataset.tab = tab;
  selectButton($('nav'), $('nav [data-tab="' + tab + '"]'), 'aria-current');
  if (tab === 'send') setFilter('all');
  window.scrollTo(0, 0);
  enter($('#' + tab + 'Page'));
}
$('nav').onclick = (e) => {
  const b = e.target.closest('button');
  if (b) showTab(b.dataset.tab);
};
$('#allRecords').onclick = () => showTab('records');
compact.addEventListener('change', () => {
  if (!state) return;
  if (compact.matches) showTab('send');
  else setFilter('all');
});
function setMode(next) {
  if (next === mode) return;
  mode = next;
  $('#drop').hidden = mode !== 'file';
  $('#compose').hidden = mode === 'file';
  selectButton($('#mode'), $('[data-mode="' + mode + '"]'));
  enter($(mode === 'file' ? '#drop' : '#compose'));
}
$('#mode').onclick = (e) => {
  const b = e.target.closest('button');
  if (b) setMode(b.dataset.mode);
};
function adaptInput() {
  const touch = matchMedia('(pointer:coarse)').matches || navigator.maxTouchPoints > 0;
  $('#drop h3').textContent = touch || compact.matches ? '选择要发送的内容' : '将文件拖放到这里';
  document.body.classList.toggle('touch', touch);
}
adaptInput();
window.addEventListener('resize', adaptInput);
const isURL = (s) => /^https?:\/\/[^\s]+$/i.test(s);
$('#message').oninput = () => {
  const text = $('#message').value,
    n = new TextEncoder().encode(text).length;
  $('#counter').textContent = bytes(n) + ' / 32 KB';
  $('#sendText').disabled = n > 32768;
  $('#sendText').innerHTML = icon('send') + (isURL(text) ? '发送网址' : '发送文本');
};
$('#sendText').onclick = async () => {
  const text = $('#message').value;
  if (!current()) return $('#target').click();
  if (!text.trim()) return toast('请先输入文本或网址');
  $('#sendText').disabled = true;
  try {
    await api('items', 'POST', { to: selected, kind: isURL(text) ? 'url' : 'text', text });
    if ($('#message').value === text) $('#message').value = '';
    toast('内容已发送', 'done');
    setFilter('all');
    await sync();
  } catch (e) {
    toast(e.message);
  } finally {
    $('#message').oninput();
  }
};

function setFilter(f) {
  if (filter === f) return;
  filter = f;
  selectButton($('#filter'), $('[data-filter="' + f + '"]'));
  renderRows();
  enter($('#log'));
}
$('#filter').onclick = (e) => {
  const b = e.target.closest('button');
  if (b) setFilter(b.dataset.filter);
};
const visible = (t) => filter === 'all' || (t.from === state.me.id) === (filter === 'out');
const rowType = (t) =>
  t.kind !== 'file'
    ? t.kind
    : /\.(jpe?g|png|webp|heic|gif|avif)$/i.test(t.name)
      ? 'photo'
      : /\.(mp4|mov|mkv|webm|avi)$/i.test(t.name)
        ? 'video'
        : /\.pdf$/i.test(t.name)
          ? 'pdf'
          : /\.(zip|7z|rar|tar|gz)$/i.test(t.name)
            ? 'archive'
            : 'file';
const rates = new Map();
function observeProgress(items) {
  const now = Date.now();
  const active = new Set();
  for (const t of items) {
    if (t.status !== 'uploading') continue;
    active.add(t.id);
    const last = rates.get(t.id);
    if (!last || last.offset !== t.offset) {
      const speed = last ? ((t.offset - last.offset) * 1000) / Math.max(now - last.at, 1) : 0;
      rates.set(t.id, { offset: t.offset, at: now, speed });
    } else if (now - last.at > 12000) last.speed = 0;
  }
  for (const id of rates.keys()) if (!active.has(id)) rates.delete(id);
}
function row(t) {
  const type = rowType(t);
  const out = t.from === state.me.id,
    pending = t.status === 'uploading',
    cancelled = t.status === 'cancelled';
  let action = '',
    status;
  if (pending) {
    status =
      '<div class="pending"><small><span class="phase"></span><span class="fraction"></span><span class="rate"></span><span class="eta"></span></small><progress max="' +
      t.size +
      '" value="' +
      t.offset +
      '" aria-label="传输进度"></progress></div>';
    if (out) action = '<button class="soft" data-action="toggle"></button>';
    action +=
      '<button class="icon" aria-label="取消传输" title="取消传输" data-action="cancel">' +
      icon('close') +
      '</button>';
  } else {
    status =
      '<div class="status">' +
      icon(cancelled ? 'cancelled' : 'done') +
      (cancelled ? '已取消' : out ? '已发送' : '已接收') +
      '</div>';
    if (!cancelled)
      action =
        t.kind === 'file'
          ? '<a class="soft" href="/api/items/' +
            t.id +
            '/file" download>' +
            icon('download') +
            '下载</a>'
          : '<button class="soft" data-action="view">' + icon('copy') + '查看</button>';
    action +=
      '<button class="icon" data-action="detail" title="详情与清理" aria-label="详情与清理">' +
      icon('more') +
      '</button>';
  }
  const title = t.kind === 'file' ? t.name : t.text || t.name;
  const item = document.createElement('div');
  item.className = 'row';
  item.dataset.id = t.id;
  item.dataset.status = t.status;
  item.innerHTML =
    '<span class="tile">' +
    icon(type === 'pdf' ? 'fileText' : type) +
    '</span><div class="grow"><button class="expand" data-action="expand" aria-expanded="false"><strong title="' +
    esc(title) +
    '">' +
    esc(title) +
    '</strong></button><p><span class="ellipsis">' +
    esc(t.sender) +
    '</span>' +
    icon('arrow') +
    '<span class="ellipsis">' +
    esc(t.receiver) +
    '</span><span>· ' +
    bytes(t.size) +
    '</span><time>' +
    timestamp(t.time) +
    '</time></p></div>' +
    status +
    '<div class="actions">' +
    action +
    '</div>';
  return item;
}
function updateMeter(el, t) {
  const job = tasks.get(t.id),
    out = t.from === state.me.id;
  const meter = job?.loaded ?? t.offset,
    rate = job?.speed || (!out && rates.get(t.id)?.speed);
  const [symbol, label] = job?.error
    ? ['warn', '失败，点击重试']
    : job?.paused
      ? ['pause', '已暂停']
      : job?.label
        ? ['timer', job.label]
        : out && !job
          ? ['upload', '重选文件续传']
          : ['', ''];
  const btn = el.querySelector('[data-action=toggle]');
  if (btn) btn.textContent = !job ? '续传' : job.error ? '重试' : job.paused ? '继续' : '暂停';
  const phase = el.querySelector('.phase');
  phase.innerHTML = symbol ? icon(symbol) + esc(label) + ' · ' : '';
  phase.title = job?.error || '';
  phase.classList.toggle('error', !!job?.error);
  const percent = Math.min(99.9, (100 * meter) / t.size).toFixed(1) + '%';
  number(el.querySelector('.fraction'), percent);
  el.querySelector('.rate').textContent = !label && rate > 0 ? ' · ' + bytes(rate) + '/s · 剩余 ' : '';
  number(el.querySelector('.eta'), !label && rate > 0 ? duration((t.size - meter) / rate) : '');
  el.querySelector('progress').value = meter;
}
function reconcile(parent, items) {
  const old = new Map(Array.from(parent.querySelectorAll('.row'), (el) => [el.dataset.id, el]));
  const moves = [];
  let prev = parent.querySelector('.sub');
  for (const item of items) {
    let el = old.get(item.id);
    if (el && el.dataset.status !== item.status) {
      el.remove();
      el = null;
    }
    const first = el?.getBoundingClientRect();
    if (!el) el = row(item);
    if (item.status === 'uploading') updateMeter(el, item);
    const position = prev ? prev.nextElementSibling : parent.firstElementChild;
    if (el !== position) parent.insertBefore(el, position);
    if (first && first.bottom > 0 && first.top < innerHeight + 200) moves.push([el, first.top]);
    else if (!first && state.items.length < 60) enter(el);
    old.delete(item.id);
    prev = el;
  }
  for (const el of old.values()) el.remove();
  for (const [el, y] of moves) {
    const delta = y - el.getBoundingClientRect().top;
    if (delta && Math.abs(delta) < 240) move(el, 0, delta);
  }
}
function renderRows(onlyProgress = false) {
  if (!state) return;
  const active = state.items.filter((t) => t.status === 'uploading' && visible(t));
  const queue = $('#queue'),
    log = $('#log');
  if (active.length) {
    if (!queue.querySelector('.sub'))
      queue.innerHTML = '<div class="sub flex">传输队列 <span class="count"></span></div>';
    number(queue.querySelector('.count'), String(active.length));
    reconcile(queue, active);
  } else queue.replaceChildren();
  if (onlyProgress) return;
  const history = state.items.filter((t) => t.status !== 'uploading' && visible(t));
  if (history.length || active.length) {
    log.querySelector('.nothing')?.remove();
    reconcile(log, history);
  } else if (!log.querySelector('.nothing')) {
    log.innerHTML = '<div class="nothing">' + icon('inbox') + '暂无传输记录</div>';
  }
  $('#clear').disabled = !history.length;
}
function clearItems(items) {
  if (!items.length) return;
  const msg = local
    ? '将从双方历史中移除所选记录，并永久删除主机上对应的文件和文本。请先另存重要内容。'
    : '仅从这台设备的历史记录中移除，主机上的内容会保留。';
  confirmAction('清理 ' + decimal.format(items.length) + ' 条记录', msg, '确认清理', async () => {
    for (const t of items) await api('items/' + t.id, 'DELETE');
  });
}
$('#clear').onclick = () =>
  clearItems(state.items.filter((t) => t.status !== 'uploading' && visible(t)));
function details(t) {
  popup(
    '传输详情',
    '<strong>' +
      esc(t.name) +
      '</strong><p>' +
      esc(t.sender) +
      ' → ' +
      esc(t.receiver) +
      '<br>' +
      timestamp(t.time) +
      ' · ' +
      decimal.format(t.size) +
      ' 字节</p>' +
      (t.sha256 && t.status === 'complete' ? '<small>SHA-256<br>' + t.sha256 + '</small>' : '') +
      (t.kind === 'file' && t.status === 'complete'
        ? '<p>部分文件会增加 .download 后缀。请先检查文件来源。' + (local ? '' : ' ' + hint) + '</p>'
        : '') +
      '<button id="deleteOne" class="secondary danger">清理此记录</button>',
  );
  $('#deleteOne').onclick = () => clearItems([t]);
}
$('.history').addEventListener('click', async (e) => {
  const b = e.target.closest('[data-action]');
  if (!b) return;
  const id = b.closest('.row').dataset.id,
    t = state.items.find((v) => v.id === id);
  const job = tasks.get(id);
  switch (b.dataset.action) {
    case 'expand': {
      const expanded = b.closest('.row').classList.toggle('expanded');
      b.setAttribute('aria-expanded', String(expanded));

      if (expanded && t.kind !== 'file' && !b.dataset.full) {
        try {
          const full = await api('items/' + id);
          b.querySelector('strong').textContent = full.text;
          b.dataset.full = 'yes';
        } catch (err) {
          toast(err.message);
        }
      }
      break;
    }
    case 'detail':
      details(t);
      break;
    case 'view':
      try {
        const full = await api('items/' + id);
        copy(full.text, full.name, true);
      } catch (err) {
        toast(err.message);
      }
      break;
    case 'cancel':
      confirmAction('取消传输', '已上传的分块将被删除。', '确认取消', async () => {
        if (job) {
          job.paused = true;
          job.xhr?.abort();
        }
        for (let i = 0; ; i++) {
          try {
            await api('items/' + id + '/cancel', 'POST');
            break;
          } catch (err) {
            if (i >= 8 || err.status !== 409) throw err;
            await wait(300);
          }
        }
        tasks.delete(id);
      });
      break;
    case 'toggle':
      if (!job) {
        resumeID = id;
        $('#resumeFile').click();
        return;
      }
      if (job.paused || job.error) {
        job.error = '';
        job.paused = false;
        job.label = '等待发送';
        pump();
      } else {
        job.paused = true;
        job.xhr?.abort();
      }
      renderRows();
      break;
  }
});
$('#resumeFile').onchange = (e) => {
  const file = e.target.files[0];
  e.target.value = '';
  if (!file) return;
  const row = state.items.find((t) => t.id === resumeID);
  if (!row || row.name !== file.name || row.size !== file.size)
    return toast('请选择原文件，名称和大小必须一致');
  schedule(row, file, true);
};
function schedule(t, file, check) {
  tasks.set(t.id, { id: t.id, file, check, loaded: t.offset, label: '等待发送' });
  pump();
}
let running = 0;
function pump() {
  for (const job of tasks.values()) {
    if (running >= 2) break;
    if (job.running || job.paused || job.error) continue;
    running++;
    job.running = true;
    upload(job)
      .catch((e) => {
        if (!job.paused) {
          if (e.mismatch) tasks.delete(job.id);
          else job.error = e.message;
          toast(e.message);
        }
      })
      .finally(async () => {
        job.running = false;
        running--;
        renderRows();
        pump();
        await sync();
      });
  }
}
async function sendFiles(list) {
  if (!current()) return $('#target').click();
  const to = selected;
  setFilter('all');
  for (const file of list) {
    try {
      const item = await api('items', 'POST', { to, kind: 'file', name: file.name, size: file.size });
      if (!state) return;
      if (!state.items.some((t) => t.id === item.id)) state.items.unshift(item);
      if (file.size) schedule(item, file, false);
      renderRows();
    } catch (e) {
      toast(file.name + ' · ' + e.message);
      if (!e.status || e.status !== 400) break;
    }
  }
  await sync();
}
for (const [btn, input] of [
  ['#choose', '#files'],
  ['#album', '#photos'],
]) {
  $(btn).onclick = () => {
    if (!current()) $('#target').click();
    else $(input).click();
  };
  $(input).onchange = (e) => {
    const list = Array.from(e.target.files);
    e.target.value = '';
    sendFiles(list);
  };
}
for (const type of ['dragover', 'drop']) window.addEventListener(type, (e) => e.preventDefault());
$('#drop').ondragover = () => $('#drop').classList.add('dragging');
$('#drop').ondragleave = () => $('#drop').classList.remove('dragging');
$('#drop').ondrop = (e) => {
  $('#drop').classList.remove('dragging');
  sendFiles(Array.from(e.dataTransfer.files));
};
async function put(job, offset, buffer) {
  // WebCrypto is available on loopback and trusted HTTPS. The bundled implementation
  // also supports plain HTTP on the LAN without contacting external services.
  const hash =
    window.isSecureContext && crypto.subtle
      ? Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256', buffer)), (byte) =>
          byte.toString(16).padStart(2, '0'),
        ).join('')
      : sha256(buffer);
  if (job.paused) throw new Error('已暂停');
  return new Promise((resolve, reject) => {
    const xhr = (job.xhr = new XMLHttpRequest());
    xhr.open('PUT', '/api/items/' + job.id + '/chunk?offset=' + offset);
    xhr.setRequestHeader('X-AirBridge', '1');
    xhr.setRequestHeader('X-Chunk-SHA256', hash);
    xhr.timeout = 130000;
    xhr.responseType = 'json';
    xhr.upload.onprogress = (e) => {
      job.loaded = offset + e.loaded;
      job.speed =
        ((job.loaded - job.startOffset) * 1000) / Math.max(100, performance.now() - job.started);
      job.label = '';
    };
    xhr.onload = () =>
      xhr.status === 200
        ? resolve(xhr.response)
        : reject(
            Object.assign(new Error(xhr.response?.error || '分块写入失败'), { status: xhr.status }),
          );
    xhr.onerror = xhr.onabort = xhr.ontimeout = () => reject(new Error('传输已中断'));
    xhr.send(buffer);
  });
}
async function upload(job) {
  // Per-task memory stays bounded by the current slice and hash state.
  const { id, file } = job,
    chunk = state.chunkSize;
  let retries = 0,
    t;
  while (!job.paused) {
    try {
      if (!t) {
        t = await api('items/' + id);
        if (t.status !== 'uploading') break;
        job.loaded = job.startOffset = t.offset;
        job.started = performance.now();
        job.speed = 0;
        // A File cannot survive a reload. Confirm the reselected prefix before appending.
        if (job.check && t.offset) {
          const hash = sha256.create();
          for (let pos = 0; pos < t.offset; pos += chunk) {
            if (job.paused) return;
            job.label = '核对原文件 ' + ((pos / t.offset) * 100).toFixed(1) + '%';
            hash.update(await file.slice(pos, Math.min(pos + chunk, t.offset)).arrayBuffer());
          }
          if (hash.hex() !== t.sha256)
            throw Object.assign(new Error('文件内容不一致，请重选原文件'), { mismatch: true });
        }
        job.check = false;
      }
      if (t.status !== 'uploading') break;
      const buffer = await file.slice(t.offset, t.offset + chunk).arrayBuffer();
      if (job.paused) return;
      job.label = '';
      t = await put(job, t.offset, buffer);
      job.loaded = t.offset;
      retries = 0;
    } catch (err) {
      if (job.paused) return;
      if (err.status === 409) job.check = true;
      if (err.mismatch || [400, 401, 403, 404, 507].includes(err.status) || ++retries > 3) throw err;
      job.label = '重试中 ' + retries + '/3';
      t = null;
      await wait(600 * 2 ** (retries - 1));
    }
  }
  if (!job.paused || t?.status === 'complete') tasks.delete(id);
}
setInterval(() => {
  tick();
  if (running && state) renderRows(true);
}, 300);
async function poll() {
  if (state) await sync();
  setTimeout(poll, document.hidden ? 7000 : 2200);
}
window.addEventListener('online', () => sync());
window.addEventListener('pageshow', (e) => {
  if (e.persisted) sync();
});
document.addEventListener('visibilitychange', () => {
  if (!document.hidden && state) sync();
});
(async () => {
  const secret = new URLSearchParams(location.hash.slice(1)).get('host');
  if (secret && local) {
    history.replaceState(null, '', location.pathname);
    try {
      await api('login', 'POST', { secret });
    } catch (e) {
      toast(e.message);
    }
  }
  await sync();
  setTimeout(poll, 2200);
})();
