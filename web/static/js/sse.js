// 全局 SSE 客户端：单连接订阅运行状态与日志事件，断线指数退避重连。
import { eventSourceURL } from './api.js';

export function connectSSE(handlers) {
  let es = null;
  let retry = 0;
  let closed = false;
  let timer = null;

  function setOnline(online) {
    handlers.status?.(online);
  }

  function open() {
    if (closed) return;
    es = new EventSource(eventSourceURL('/events'));

    es.addEventListener('ready', () => {
      const reconnected = retry > 0;
      retry = 0;
      setOnline(true);
      if (reconnected) handlers.reconnect?.();
    });
    es.addEventListener('run_update', (e) => {
      handlers.runUpdate?.(JSON.parse(e.data));
    });
    es.addEventListener('run_log', (e) => {
      handlers.runLog?.(JSON.parse(e.data));
    });
    es.onerror = () => {
      setOnline(false);
      es.close();
      if (closed) return;
      retry = Math.min(retry + 1, 5);
      timer = setTimeout(open, retry * 3000);
    };
  }

  open();
  return {
    close() {
      closed = true;
      clearTimeout(timer);
      es?.close();
    },
  };
}
