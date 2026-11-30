import { readonly, ref } from 'vue';

const initialRetryDelay = 500;
const maximumRetryDelay = 10_000;

export const createSocket = ({ endpoint, onOpen, onMessage, onDisconnect }) => {
  const connected = ref(false);
  const url = new URL(endpoint, window.location.href);
  if (url.protocol === 'https:' || url.protocol === 'http:') {
    url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
  }
  let socket;
  let retry;
  let retryDelay = initialRetryDelay;
  let disposed = false;

  const disconnect = () => {
    if (!connected.value) return;
    connected.value = false;
    onDisconnect?.();
  };

  const reconnect = () => {
    if (disposed) return;
    clearTimeout(retry);
    retry = setTimeout(connect, retryDelay);
    retryDelay = Math.min(maximumRetryDelay, retryDelay * 2);
  };

  const connect = () => {
    if (disposed || socket) return;
    clearTimeout(retry);
    let connection;
    try {
      connection = new WebSocket(url);
    } catch {
      reconnect();
      return;
    }
    socket = connection;
    connection.addEventListener('open', () => {
      if (socket !== connection) return;
      retryDelay = initialRetryDelay;
      onOpen?.();
      if (socket === connection) connected.value = true;
    });
    connection.addEventListener('message', ({ data }) => {
      if (socket === connection && connected.value) onMessage?.(data);
    });
    connection.addEventListener('close', () => {
      if (socket !== connection) return;
      socket = undefined;
      disconnect();
      if (!socket) reconnect();
    });
  };

  const send = data => {
    if (!connected.value || socket?.readyState !== WebSocket.OPEN) throw new Error('WebSocket is disconnected.');
    socket.send(data);
  };

  const close = (code, reason) => {
    disconnect();
    socket?.close(code, reason);
  };

  const dispose = () => {
    disposed = true;
    clearTimeout(retry);
    const connection = socket;
    socket = undefined;
    disconnect();
    connection?.close();
  };

  return { connected: readonly(connected), connect, send, close, dispose };
};
