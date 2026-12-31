import { ApiError } from './api'

/** User-facing text; `overrides` lets a screen explain what a status means there. */
export function describe(error: unknown, overrides: Partial<Record<number, string>> = {}): string {
  if (!(error instanceof ApiError)) return 'Có lỗi trong ứng dụng. Hãy tải lại trang.'
  const known = overrides[error.status]
  if (known) return known
  if (error.code === 'refresh_unavailable') return 'Chưa gia hạn được phiên đăng nhập. Kiểm tra mạng rồi thử lại.'
  switch (error.status) {
    case 0:
      return 'Không kết nối được máy chủ. Kiểm tra mạng rồi thử lại.'
    case 400:
      return 'Dữ liệu chưa hợp lệ. Hãy kiểm tra lại.'
    case 401:
      return 'Phiên đăng nhập đã hết hạn. Hãy đăng nhập lại.'
    case 403:
      return 'Tài khoản này không có quyền thực hiện.'
    case 404:
      return 'Không tìm thấy dữ liệu. Có thể nó vừa thay đổi.'
    case 409:
      return 'Dữ liệu vừa được người khác thay đổi. Hãy xem lại rồi thử lại.'
    case 429:
      return 'Thao tác quá nhiều lần. Hãy chờ một lúc rồi thử lại.'
    default:
      return `Máy chủ gặp lỗi (${error.status}).${error.requestId ? ` Mã tra cứu: ${error.requestId}` : ''}`
  }
}
