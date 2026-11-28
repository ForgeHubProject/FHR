// Files a build plugin inlines as data (build.mjs, `assetQuery`): `?text` as a
// string, `?binary` as bytes. Only the decoder chunks use them.
declare module "*?text" {
  const text: string;
  export default text;
}
declare module "*?binary" {
  const bytes: Uint8Array;
  export default bytes;
}
