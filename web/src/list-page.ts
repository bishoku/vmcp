export const pageSize = 20
export const pageStart = (page: number, total: number) =>
  Math.min(page, Math.max(0, Math.ceil(total / pageSize) - 1)) * pageSize
