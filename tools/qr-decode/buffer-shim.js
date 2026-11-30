// bc-ur과 그 의존성은 전역 Buffer와 process를 쓴다. esbuild inject로 그 참조만
// 번들 안의 값으로 연결하고, 전역(window)에는 아무것도 남기지 않는다.
export { Buffer } from 'buffer';
export const process = {
  env: {},
  nextTick: (fn, ...args) => { Promise.resolve().then(() => fn(...args)); },
};
