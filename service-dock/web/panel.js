const byId = id => document.getElementById(id);
const labels = {active: '运行中', inactive: '已停止', failed: '异常', activating: '启动中', deactivating: '停止中', reloading: '重载中'};
const verbs = {start: '启动', stop: '停止', restart: '重启', delete: '取消管理', schedule: '定时'};
let records = [], loaded = false, busy = false, previous = null, syncError = false, filter = 'all';

function icon(name) {
  const image = document.createElement('img');
  image.src = `/vendor/icons/${name}.svg`;
  image.alt = '';
  return image;
}

function element(tag, css, text) {
  const node = document.createElement(tag);
  node.className = css;
  node.textContent = text;
  return node;
}

function render() {
  const query = byId('search').value.toLowerCase().trim();
  const shown = records.filter(item => `${item.name} ${item.cwd}`.toLowerCase().includes(query) &&
    (filter === 'all' || filter === (['active', 'inactive', 'failed'].includes(item.state) ? item.state : 'other')));
  for (const [id,state] of Object.entries({total:null,running:'active',stopped:'inactive',failed:'failed'})) {
    byId(id).textContent = loaded ? records.filter(item => !state || item.state === state).length : '—';
  }
  byId('empty').hidden = shown.length > 0;
  byId('empty-title').textContent = !loaded ? '服务目录不可用' : records.length ? '没有匹配的服务' : '还没有登记的服务';
  byId('empty-copy').textContent = !loaded ? '连接恢复后会自动重试。' : records.length ? '调整搜索词或状态筛选。' : '打开接入指南，让 Agent 启动第一个服务。';
  const signature = JSON.stringify(shown);
  if (signature === previous) return;
  previous = signature;
  byId('rows').replaceChildren(...shown.map(item => {
    const row = element('article', 'row grid', '');
    const identity = element('div','identity','');
    const tile = element('span','service-icon','');
    tile.append(icon(item.customStop ? 'square-terminal' : 'package'));
    const info = element('div', '', '');
    info.append(element('strong', '', item.name), element('span', 'meta', item.cwd + (item.pid ? ` · PID ${item.pid}` : '')));
    info.title = info.lastChild.textContent;
    if (item.url) {
      const link = element('a', 'access-link', '');
      link.href = item.url;
      link.target = '_blank';
      link.rel = 'noopener noreferrer';
      link.title = item.url;
      link.setAttribute('aria-label', `访问 ${item.name}：${item.url}（在新标签页打开）`);
      link.append(icon('arrow-up-right'), element('span', 'meta', item.url));
      info.append(link);
    }
    const times = ['start','stop'].filter(key => item.schedule[key]).map(key => `${item.schedule[key]} ${verbs[key]}`);
    if (times.length) info.append(element('span', 'mode', `每天 ${times.join(' · ')}`));
    identity.append(tile,info);
    const actions = element('div', 'actions', '');
    for (const verb of (item.state === 'active' ? ['restart', 'stop'] : ['inactive', 'failed'].includes(item.state) ? ['start'] : [])) {
      const button = element('button', verb === 'stop' ? 'act' : 'act primary', verbs[verb]);
      button.setAttribute('aria-label', `${verbs[verb]} ${item.name}`);
      button.prepend(icon({restart:'refresh-cw',stop:'square',start:'play'}[verb]));
      button.onclick = () => change(item.name, verb);
      actions.append(button);
    }
    const timer = element('button', 'act', '定时');
    timer.setAttribute('aria-label', `设置 ${item.name} 的定时`);
    timer.onclick = () => {
      byId('schedule-name').textContent = item.name;
      byId('start-time').value = item.schedule.start;
      byId('stop-time').value = item.schedule.stop;
      byId('schedule-error').textContent = '';
      byId('schedule').showModal();
    };
    actions.append(timer);
    const remove = element('button', 'act danger', '取消管理');
    remove.setAttribute('aria-label', `取消管理 ${item.name}`);
    remove.onclick = () => {
      if (confirm(`将 ${item.name} 移出服务列表并清除定时设置？不会启动或停止服务，项目文件和日志也会保留。`)) change(item.name, 'delete');
    };
    actions.append(remove);
    row.append(identity, element('span', `badge ${item.state}`, labels[item.state] || item.state), element('span','mode',item.customStop ? '项目命令' : '进程树'), actions);
    return row;
  }));
}

function notice(message) {
  byId('notice').textContent = message;
  byId('notice').hidden = !message;
}

async function request(path, options) {
  const response = await fetch(path, options);
  const platform = response.headers.get('X-Dock-OS');
  if (platform) byId('platform').textContent = `Go / ${platform === 'windows' ? 'Windows' : 'Linux'}`;
  const data = await response.json();
  if (!response.ok) throw new Error(data.error || `HTTP ${response.status}`);
  return data;
}

async function refresh() {
  if (busy) return;
  busy = true;
  try {
    records = await request('/api/services');
    loaded = true;
    if (syncError) notice('');
    syncError = false;
    byId('sync').textContent = `已同步 ${new Date().toLocaleTimeString('zh-CN', {hour12:false})}`;
    byId('sync-dot').classList.remove('off');
  } catch (error) {
    syncError = true;
    byId('sync').textContent = '同步失败 · 将自动重试';
    byId('sync-dot').classList.add('off');
    notice(error.message);
  } finally { busy = false; render(); }
}

const hostPanel = byId('host-stats');
let readingHost = false;

function formatBytes(bytes) {
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB'];
  let unit = 0;
  while (bytes >= 1024 && unit < units.length - 1) {
    bytes /= 1024;
    unit++;
  }
  return `${bytes.toFixed(unit ? 1 : 0)} ${units[unit]}`;
}

function renderHost(data) {
  const windows = data?.platform === 'windows';
  const load = data?.load;
  const cpu = data?.cpu;
  const formatSpace = space => space ? `${formatBytes(space.used)} / ${formatBytes(space.total)}` : null;
  byId('host-load-label').textContent = windows ? 'CPU 等待队列' : '系统负载（1 分钟）';
  for (const [key, text, percent] of [
    ['load', load == null ? null : load.toFixed(windows ? 0 : 2), !windows && load != null ? load / data.cpus * 100 : null],
    ['cpu', cpu == null ? null : `${cpu.toFixed(1)}%`, cpu],
    ['memory', formatSpace(data?.memory), data?.memory ? data.memory.used / data.memory.total * 100 : null],
  ]) {
    byId(`host-${key}`).textContent = text ?? '—';
    const meter = byId(`host-${key}-meter`);
    meter.hidden = key === 'load' && windows;
    if (percent == null) meter.removeAttribute('value');
    else meter.value = Math.min(percent, 100);
  }
  const disks = data?.disks?.length ? data.disks : [{path: '物理磁盘'}];
  byId('host-disks').replaceChildren(...disks.map(disk => {
    const row = element('div', '', '');
    const label = element('dt', '', '');
    label.append(icon('hard-drive'), element('span', '', disk.path));
    const text = disk.used != null ? formatSpace(disk) : disk.total ? `— / ${formatBytes(disk.total)}` : '—';
    const usage = element('dd', '', text);
    if (disk.used != null && disk.total) {
      const meter = document.createElement('meter');
      meter.max = 100;
      meter.value = disk.used / disk.total * 100;
      meter.setAttribute('aria-hidden', 'true');
      usage.append(meter);
    }
    row.append(label, usage);
    return row;
  }));
  for (const [key, value] of Object.entries({read: data?.diskRead, write: data?.diskWrite, upload: data?.upload, download: data?.download})) {
    byId(`host-${key}`).textContent = value == null ? '—' : `${formatBytes(value)}/s`;
  }
}

async function refreshHost() {
  if (readingHost || document.hidden || !hostPanel.matches(':popover-open')) return;
  readingHost = true;
  const status = byId('host-status');
  try {
    renderHost(await request('/api/host', {signal: AbortSignal.timeout(5000)}));
    status.hidden = true;
  } catch {
    renderHost(null);
    const message = '读取本机统计失败，稍后自动重试。';
    if (status.textContent !== message) status.textContent = message;
    status.hidden = false;
  } finally {
    readingHost = false;
  }
}

async function change(name, verb, query = '') {
  if (busy) return false;
  busy = true;
  document.querySelectorAll('.act').forEach(button => { button.disabled = true; });
  notice('');
  try {
    await request(`/api/services/${encodeURIComponent(name)}/${verb}${query}`, {method:'POST', headers:{'X-Dock-Action':'1'}});
    return true;
  } catch (error) {
    const message = `${verbs[verb]}失败：${error.message}`;
    if (verb === 'schedule') byId('schedule-error').textContent = message;
    else notice(message);
    return false;
  }
  finally {
    busy = false;
    document.querySelectorAll('.act').forEach(button => { button.disabled = false; });
    await refresh();
  }
}

byId('cancel-schedule').onclick = () => byId('schedule').close();
byId('schedule-form').onsubmit = async event => {
  event.preventDefault();
  const params = new URLSearchParams({start: byId('start-time').value, stop: byId('stop-time').value});
  if (await change(byId('schedule-name').textContent, 'schedule', `?${params}`)) byId('schedule').close();
};
byId('guide').onclick = () => byId('help').showModal();
byId('refresh').onclick = async () => {
  if (busy) return;
  const glyph = byId('refresh').querySelector('img');
  glyph.classList.add('animate__animated','animate__rotateIn');
  glyph.addEventListener('animationend', () => glyph.classList.remove('animate__animated','animate__rotateIn'), {once:true});
  notice(''); await refresh();
};
byId('search').oninput = render;
document.querySelectorAll('[data-filter]').forEach(tab => tab.onclick = () => {
  filter = tab.dataset.filter;
  document.querySelectorAll('[data-filter]').forEach(item => item.setAttribute('aria-pressed', String(item === tab)));
  render();
});
byId('address').textContent = location.host;
byId('host-address').textContent = location.host;
hostPanel.addEventListener('toggle', refreshHost);
setInterval(refreshHost, 2000);
refresh();
setInterval(() => { if (!document.hidden && !byId('schedule').open) refresh(); }, 5000);
