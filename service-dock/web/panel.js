const byId = id => document.getElementById(id);
const labels = {active: '运行中', inactive: '已停止', failed: '异常', activating: '启动中', deactivating: '停止中', reloading: '重载中'};
const verbs = {start: '启动', stop: '停止', restart: '重启'};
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
    identity.append(tile,info);
    const actions = element('div', 'actions', '');
    for (const verb of (item.state === 'active' ? ['restart', 'stop'] : ['inactive', 'failed'].includes(item.state) ? ['start'] : [])) {
      const button = element('button', verb === 'stop' ? 'act' : 'act primary', verbs[verb]);
      button.setAttribute('aria-label', `${verbs[verb]} ${item.name}`);
      button.prepend(icon({restart:'refresh-cw',stop:'square',start:'play'}[verb]));
      button.onclick = () => change(item.name, verb);
      actions.append(button);
    }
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

async function change(name, verb) {
  if (busy) return;
  busy = true;
  document.querySelectorAll('.act').forEach(button => { button.disabled = true; });
  notice('');
  try {
    await request(`/api/services/${encodeURIComponent(name)}/${verb}`, {method:'POST', headers:{'X-Dock-Action':'1'}});
  } catch (error) { notice(`${verbs[verb]}失败：${error.message}`); }
  finally {
    busy = false;
    document.querySelectorAll('.act').forEach(button => { button.disabled = false; });
    await refresh();
  }
}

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
refresh();
setInterval(() => { if (!document.hidden) refresh(); }, 5000);
