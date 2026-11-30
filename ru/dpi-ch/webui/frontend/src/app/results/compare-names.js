// Go compares UTF-8 strings in Unicode code point order.
export const compareNames = (left, right) => {
  if (left === right) return 0;
  const length = Math.min(left.length, right.length);
  for (let index = 0; index < length;) {
    const a = left.codePointAt(index);
    const b = right.codePointAt(index);
    if (a !== b) return a - b;
    index += a > 0xffff ? 2 : 1;
  }
  return left.length - right.length;
};
