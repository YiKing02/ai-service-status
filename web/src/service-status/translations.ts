const translations: Record<string, string> = {
  "Status": "状态",
  "Latency": "延迟",
  "Duration": "耗时",
  "Healthy": "正常",
  "First token": "首 Token",
  "Refresh": "刷新",
  "Generation success rate": "生成成功率"
}

export function t(key: string): string { return translations[key] ?? key }
