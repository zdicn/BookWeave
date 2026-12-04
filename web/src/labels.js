// Human-friendly Chinese labels for backend enum values.
const MAPS = {
  status: {
    pending: '等待中',
    queued: '排队中',
    running: '运行中',
    processing: '处理中',
    paused: '已暂停',
    done: '已完成',
    done_with_errors: '完成（有错误）',
    failed: '失败',
    interrupted: '已中断',
    canceled: '已取消',
    partial: '部分完成',
    active: '启用',
    disabled: '已停用',
  },
  jobType: {
    run: '全流程',
    analyze: '仅分析',
    products: '仅生成产物',
  },
  mode: {
    auto: '批量无人值守',
    guided: '人工引导',
  },
  stage: {
    job: '任务',
    book: '书籍',
    chunk: '分块',
    analyze: '分析',
    llm: '模型',
    render: '事实渲染',
    digest: '摘要',
    brief: '设定卡',
    prompt: '核心提示词',
    worldbook: '世界书',
    landing: '引导页',
    posttx: '文风铁律',
    package: 'JSON 打包',
  },
  kind: {
    character: '人物',
    relation: '关系',
    event: '事件',
    setting: '设定',
    special: '特殊设定',
  },
  level: {
    info: '信息',
    warn: '警告',
    error: '错误',
  },
}

export function label(group, value, fallback) {
  if (value === undefined || value === null || value === '') return fallback || ''
  return (MAPS[group] || {})[value] || fallback || String(value)
}

export const statusLabel = (v) => label('status', v)
export const jobTypeLabel = (v) => label('jobType', v)
export const modeLabel = (v) => label('mode', v)
export const stageLabel = (v) => label('stage', v)
export const kindLabel = (v) => label('kind', v)
export const levelLabel = (v) => label('level', v)

// Translate legacy English event messages stored before messages were localized.
export function humanizeMessage(msg) {
  if (!msg) return ''
  let s = String(msg)
  s = s.replace(/^job started$/, '任务已开始')
    .replace(/^job finished$/, '任务已结束')
    .replace(/^start (.+?) \((\d+) chunks\)$/, '开始分析《$1》（共 $2 块）')
    .replace(/^finished 《(.+)》$/, '《$1》处理完成')
    .replace(/^chunk (\d+)\/(\d+) failed: (.+)$/, '第 $1/$2 块失败：$3')
    .replace(/^chunk (\d+)\/(\d+) skipped after (\d+) retries$/, '第 $1/$2 块重试 $3 次后仍失败，已跳过')
    .replace(/^chunk (\d+)\/(\d+) done$/, '第 $1/$2 块完成')
    .replace(/^stage (\d+)\/(\d+) started$/, '阶段 $1/$2 开始')
    .replace(/^stage (\d+)\/(\d+) done$/, '阶段 $1/$2 完成')
    .replace(/^backfilling rolling digest$/, '正在补全滚动摘要')
    .replace(/^empty chunk text$/, '分块内容为空')
    .replace(/^no enabled LLM profile; configure BYOK first$/, '没有启用的模型配置，请先在设置中配置')
    .replace(/^no enabled LLM profile; configure a BYOK profile first$/, '没有启用的模型配置，请先在设置中添加')
    .replace(/^saved (.+)$/, '已保存：$1')
    .replace(/^(\d+) markdown files$/, '发现 $1 个 Markdown 文件')
    .replace(/^book (\d+) not found$/, '书籍 #$1 不存在')
  return s
}
