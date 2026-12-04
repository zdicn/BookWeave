export const FIELD_LABELS = {
  title: '标题',
  category: '类型判定',
  genre: '题材',
  subgenres: '子类型',
  era: '时代',
  channel: '频道语气',
  narrative_mode: '叙事视角',
  tropes: '套路元素',
  classification_basis: '判定依据',
  style_implication: '风格坐标',
  core_conflict: '核心冲突',
  type: '类型',
  trigger: '触发条件',
  target: '作用对象',
  description: '说明',
  protagonist: '主角',
  name: '名称',
  aliases: '别名',
  age: '年龄',
  gender: '性别',
  identity: '身份',
  personality: '性格',
  background: '背景',
  appearance: '外貌',
  body: '身体数据',
  initial_state: '初始状态',
  core_desire: '核心诉求',
  faction: '阵营',
  fate_hint: '结局线索',
  state_changes: '状态变化',
  playable_roles: '可扮演角色',
  directions: '创作方向',
  gameplay: '玩法设定',
  logic: '运行逻辑',
  player_actions: '玩家行为',
  world_tone: '世界基调',
  core_attributes: '核心属性',
  key_npcs: '关键 NPC',
  entry_types: '特色条目',
  reason: '入选理由',
  phases: '阶段规划',
  panel_plan: '面板规划',
  theme_checks: '主题检查',
  selected_direction: '已选创作方向',
  selected_role: '已选扮演角色',
  custom_role_idea: '自定义角色想法',
  memory_module: '记忆模块',
  encyclopedia_module: '小百科模块',
  highlight: '亮点',
  risk: '风险',
  note: '备注',
}

export function humanLabel(key) {
  return FIELD_LABELS[key] || String(key).replace(/_/g, ' ')
}

export function isScalar(value) {
  return value === null || value === undefined || ['string', 'number', 'boolean'].includes(typeof value)
}

export function displayScalar(value) {
  if (value === null || value === undefined || value === '') return '—'
  if (typeof value === 'boolean') return value ? '是' : '否'
  return String(value)
}

function indent(text, spaces) {
  return String(text)
    .split('\n')
    .map((line) => ' '.repeat(spaces) + line)
    .join('\n')
}

export function valueToMarkdown(value, level = 3) {
  if (isScalar(value)) return displayScalar(value)
  if (Array.isArray(value)) {
    if (!value.length) return '（空）'
    return value
      .map((item) => {
        if (isScalar(item)) return `- ${displayScalar(item)}`
        const title = item.name || item.title || '条目'
        const lines = [`- **${title}**`]
        for (const [k, v] of Object.entries(item)) {
          if (k === 'name' || k === 'title') continue
          if (isScalar(v)) lines.push(`  - ${humanLabel(k)}：${displayScalar(v)}`)
          else lines.push(`  - ${humanLabel(k)}：\n${indent(valueToMarkdown(v, level + 1), 4)}`)
        }
        return lines.join('\n')
      })
      .join('\n')
  }
  if (typeof value === 'object') {
    const entries = Object.entries(value)
    if (!entries.length) return '（空）'
    return entries
      .map(([k, v]) => {
        if (isScalar(v)) return `- **${humanLabel(k)}**：${displayScalar(v)}`
        return `${'#'.repeat(Math.min(level, 6))} ${humanLabel(k)}\n${valueToMarkdown(v, level + 1)}`
      })
      .join('\n\n')
  }
  return displayScalar(value)
}

export function briefToMarkdown(brief) {
  if (!brief || typeof brief !== 'object') return ''
  const lines = [`# ${brief.title || '故事设定卡'}`, '']
  if (brief.selected_direction) lines.push(`> 创作方向：${brief.selected_direction}`)
  if (brief.selected_role) lines.push(`> 玩家扮演：${brief.selected_role}`)
  if (brief.selected_direction || brief.selected_role) lines.push('')
  for (const [key, value] of Object.entries(brief)) {
    if (key === 'title' || key === 'selected_direction' || key === 'selected_role') continue
    lines.push(`## ${humanLabel(key)}`)
    lines.push(valueToMarkdown(value, 3))
    lines.push('')
  }
  return lines.join('\n').trim() + '\n'
}
