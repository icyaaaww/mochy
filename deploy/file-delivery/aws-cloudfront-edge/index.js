'use strict';

const { createHash, createHmac, timingSafeEqual } = require('node:crypto');

// Preserve CloudFront read-only headers plus signed upload headers and Range.
const keep = new Set([
  'accept-encoding', 'cdn-loop', 'content-length', 'if-modified-since',
  'if-none-match', 'if-range', 'if-unmodified-since', 'transfer-encoding', 'via', 'range',
]);
const allowedQuery = new Set([
  'X-Amz-Algorithm', 'X-Amz-Credential', 'X-Amz-Date', 'X-Amz-Expires',
  'X-Amz-SignedHeaders', 'X-Amz-Signature', 'X-Amz-Checksum-Mode', 'x-id',
  'response-content-disposition', 'response-content-type',
]);
const putHeaders = new Set([
  'content-type;host',
  'content-type;host;x-amz-checksum-sha256;x-amz-meta-sha256',
  'content-length;content-type;host;x-amz-checksum-sha256;x-amz-meta-sha256',
]);
const kidPattern = /^[A-Za-z0-9._-]{1,64}$/;
const b64urlPattern = /^[A-Za-z0-9_-]+$/;
const immutableKeyPattern = /^u\/[^/]+\/o\/[A-Za-z0-9_-]+$/;
const safeContentTypes = new Set([
  'image/png', 'image/jpeg', 'image/webp', 'image/gif',
  'application/pdf', 'text/plain', 'application/octet-stream',
]);
const safeMediaTypePattern = /^(?:audio|video)\/[a-z0-9][a-z0-9.+-]{0,63}$/;
const safeDispositionPattern = /^attachment(?:; filename="[A-Za-z0-9._-]+")?$/;
const utf8Decoder = new TextDecoder('utf-8', { fatal: true });

function encode(value) {
  return encodeURIComponent(value).replace(/[!'()*]/g, c => '%' + c.charCodeAt(0).toString(16).toUpperCase());
}

function hmac(key, value) {
  return createHmac('sha256', key).update(value).digest();
}

function sign(request, query, headers, key, date, scope) {
  const names = Object.keys(headers).sort();
  const signed = names.join(';');
  query.set('X-Amz-SignedHeaders', signed);
  const params = Array.from(query, ([k, v]) => encode(k) + '=' + encode(v)).sort().join('&');
  const canonical = [
    request.method, request.uri, params,
    names.map(k => k + ':' + headers[k] + '\n').join(''), signed, 'UNSIGNED-PAYLOAD',
  ].join('\n');
  const hash = createHash('sha256').update(canonical).digest('hex');
  const signature = hmac(key, ['AWS4-HMAC-SHA256', date, scope, hash].join('\n'));
  return { params, signature };
}

function response(status) {
  return { status, headers: {
    'access-control-allow-origin': [{ key: 'Access-Control-Allow-Origin', value: '*' }],
    'access-control-expose-headers': [{ key: 'Access-Control-Expose-Headers', value: '*' }],
    'cache-control': [{ key: 'Cache-Control', value: 'no-store' }],
    'content-security-policy': [{ key: 'Content-Security-Policy', value: 'sandbox' }],
    'x-content-type-options': [{ key: 'X-Content-Type-Options', value: 'nosniff' }],
  } };
}

function parseKeyEntry(entry) {
  if (!entry || typeof entry !== 'object' || Array.isArray(entry)) return null;
  if (typeof entry.accessKeyId !== 'string' || !entry.accessKeyId ||
      typeof entry.secretAccessKey !== 'string' || !entry.secretAccessKey) return null;
  return entry;
}

function parseCredentials(raw) {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  if ('active' in raw || 'previous' in raw) {
    const active = parseKeyEntry(raw.active);
    if (!active) return null;
    if (raw.previous === undefined || raw.previous === null) return [active];
    const previous = parseKeyEntry(raw.previous);
    if (!previous) return null;
    return [active, previous];
  }
  const single = parseKeyEntry(raw);
  return single ? [single] : null;
}

function parseModelReadKeys(raw) {
  const keys = Object.create(null);
  if (raw === undefined || raw === null) return keys;
  if (typeof raw !== 'object' || Array.isArray(raw)) return null;
  for (const [kid, secret] of Object.entries(raw)) {
    if (!kidPattern.test(kid)) return null;
    if (typeof secret !== 'string' || Buffer.byteLength(secret.trim(), 'utf8') < 32) return null;
    keys[kid] = secret;
  }
  return keys;
}

function parseSecret(raw) {
  const candidates = parseCredentials(raw);
  if (!candidates) return null;
  const modelReadKeys = parseModelReadKeys(raw.modelReadKeys);
  if (!modelReadKeys) return null;
  return { candidates, modelReadKeys };
}

function normalizeEndpointHost(s3Endpoint) {
  if (typeof s3Endpoint !== 'string' || !s3Endpoint.trim()) {
    throw new Error('s3Endpoint is required');
  }
  const raw = s3Endpoint.trim();
  const parsed = new URL(raw.includes('://') ? raw : 'https://' + raw);
  if (parsed.protocol !== 'https:' || parsed.username || parsed.password ||
      parsed.pathname !== '/' || parsed.search || parsed.hash) {
    throw new Error('s3Endpoint must be an HTTPS host without path, credentials, or query');
  }
  return parsed.host.toLowerCase();
}

function isValidImmutableKey(objKey, keyPrefix) {
  if (typeof objKey !== 'string' || !objKey || objKey.length > 512) return false;
  if (objKey.includes('..') || objKey.includes('\\') || /[\x00-\x1f\x7f]/.test(objKey)) return false;
  const segments = objKey.split('/');
  if (segments.some(seg => !seg || seg === '.')) return false;
  let rel = objKey;
  if (keyPrefix) {
    if (!rel.startsWith(keyPrefix + '/')) return false;
    rel = rel.slice(keyPrefix.length + 1);
  }
  return immutableKeyPattern.test(rel);
}

function isSafeContentType(contentType) {
  return typeof contentType === 'string' &&
    (safeContentTypes.has(contentType) || safeMediaTypePattern.test(contentType));
}

function isSafeContentDisposition(disposition) {
  return typeof disposition === 'string' && safeDispositionPattern.test(disposition);
}

function createHandler({ bucket, region, s3Endpoint, viewerHost, keyPrefix = '' }, loadKey) {
  const origin = normalizeEndpointHost(s3Endpoint);
  const normPrefix = keyPrefix ? String(keyPrefix).replace(/^\/+|\/+$/g, '') : '';

  return async event => {
    const { config, request } = event.Records[0].cf;
    const { method, uri, headers } = request;
    const expectedHost = viewerHost || config.distributionDomainName;

    if (uri === '/model') {
      if (method !== 'GET' && method !== 'HEAD') return response('405');
      if (!config.requestId || !expectedHost || request.origin?.custom?.domainName !== origin ||
          headers.host?.length !== 1 || headers.host[0].value.toLowerCase() !== expectedHost.toLowerCase()) return response('503');

      const q = new URLSearchParams(request.querystring || '');
      const queryKeys = Array.from(q.keys());
      if (queryKeys.length !== 1 || queryKeys[0] !== 'token' || q.getAll('token').length !== 1) {
        return response('403');
      }
      const token = q.get('token') || '';
      const dot = token.indexOf('.');
      if (dot <= 0 || dot !== token.lastIndexOf('.') || dot === token.length - 1) return response('403');
      const bodyB64 = token.slice(0, dot);
      const sigB64 = token.slice(dot + 1);
      if (!b64urlPattern.test(bodyB64) || !b64urlPattern.test(sigB64)) return response('403');
      const bodyBuf = Buffer.from(bodyB64, 'base64url');
      const sigBuf = Buffer.from(sigB64, 'base64url');
      if (bodyBuf.toString('base64url') !== bodyB64 || sigBuf.length !== 32 ||
          sigBuf.toString('base64url') !== sigB64) return response('403');

      let bodyText;
      try {
        bodyText = utf8Decoder.decode(bodyBuf);
      } catch {
        return response('403');
      }
      const fields = bodyText.split('\x00');
      if (fields.length !== 7) return response('403');
      const [ver, kid, tokenHost, tokenBucket, objKey, contentType, contentDisposition] = fields;
      if (ver !== 'v1' || !kidPattern.test(kid) || tokenHost !== expectedHost.toLowerCase() ||
          tokenBucket !== bucket || !isValidImmutableKey(objKey, normPrefix) ||
          !isSafeContentType(contentType) || !isSafeContentDisposition(contentDisposition)) {
        return response('403');
      }

      let rawCredentials;
      try {
        rawCredentials = await loadKey();
      } catch {
        return response('503');
      }
      const parsed = parseSecret(rawCredentials);
      if (!parsed) return response('503');
      const modelSecret = parsed.modelReadKeys[kid];
      if (!modelSecret) return response('403');
      const expectedSig = hmac(
        Buffer.from(modelSecret, 'utf8'),
        Buffer.from('mochy-edge-model-v1\x00' + bodyB64, 'utf8')
      );
      if (!timingSafeEqual(expectedSig, sigBuf)) return response('403');

      request.uri = '/' + encode(bucket) + '/' + objKey.split('/').map(encode).join('/');
      for (const name of Object.keys(headers)) {
        if (!keep.has(name)) delete headers[name];
      }
      headers.host = [{ key: 'Host', value: origin }];
      const activeKey = parsed.candidates[0];
      const date = new Date().toISOString().replace(/[:-]|\.\d{3}/g, '');
      const parts = [date.slice(0, 8), region, 's3', 'aws4_request'];
      const scope = parts.join('/');
      const signingKey = parts.reduce(hmac, 'AWS4' + activeKey.secretAccessKey);
      const upstreamQuery = new URLSearchParams({
        'X-Amz-Algorithm': 'AWS4-HMAC-SHA256',
        'X-Amz-Credential': activeKey.accessKeyId + '/' + scope,
        'X-Amz-Date': date,
        'X-Amz-Expires': '60',
        'response-content-type': contentType,
        'response-content-disposition': contentDisposition,
      });
      const signed = { host: origin, 'x-amz-cf-id': config.requestId };
      const upstream = sign(request, upstreamQuery, signed, signingKey, date, scope);
      request.querystring = upstream.params + '&X-Amz-Signature=' + upstream.signature.toString('hex');
      return request;
    }

    const prefix = '/' + bucket + '/';
    if (!uri.startsWith(prefix) || uri === prefix) return response('403');
    if (!['GET', 'HEAD', 'PUT'].includes(method)) return response('405');
    if (!config.requestId || !expectedHost || request.origin?.custom?.domainName !== origin ||
        headers.host?.length !== 1 || headers.host[0].value.toLowerCase() !== expectedHost.toLowerCase()) return response('503');

    const q = new URLSearchParams(request.querystring || '');
    for (const name of q.keys()) {
      if (!allowedQuery.has(name) || q.getAll(name).length !== 1) return response('403');
    }
    const sig = q.get('X-Amz-Signature') || '';
    q.delete('X-Amz-Signature');
    const date = q.get('X-Amz-Date') || '';
    const ttl = q.get('X-Amz-Expires') || '';
    if (q.get('X-Amz-Algorithm') !== 'AWS4-HMAC-SHA256' || !/^[a-f0-9]{64}$/.test(sig) ||
        !/^\d{8}T\d{6}Z$/.test(date) || !/^[1-9]\d{0,5}$/.test(ttl) ||
        +ttl > (method === 'PUT' ? 900 : 604800)) return response('403');
    const start = Date.parse(date.replace(/(....)(..)(..)T(..)(..)(..)Z/, '$1-$2-$3T$4:$5:$6Z'));
    const age = Date.now() - start;
    if (!Number.isFinite(age) || age < -60000 || age >= +ttl * 1000) return response('403');

    const names = q.get('X-Amz-SignedHeaders');
    if (method === 'PUT' ? !putHeaders.has(names) : names !== 'host') return response('403');
    const signed = {};
    for (const name of names.split(';')) {
      if (headers[name]?.length !== 1) return response('403');
      signed[name] = name === 'host' ? expectedHost : headers[name][0].value.trim().replace(/[ \t]+/g, ' ');
    }

    const parts = [date.slice(0, 8), region, 's3', 'aws4_request'];
    const scope = parts.join('/');
    let rawCredentials;
    try {
      rawCredentials = await loadKey();
    } catch {
      return response('503');
    }
    const parsed = parseSecret(rawCredentials);
    if (!parsed) return response('503');
    const credential = q.get('X-Amz-Credential');
    const matchedKey = parsed.candidates.find(entry => credential === entry.accessKeyId + '/' + scope);
    if (!matchedKey) return response('403');
    // Verify and re-sign with the same matched key so previous-key rollback stays valid.
    const key = parts.reduce(hmac, 'AWS4' + matchedKey.secretAccessKey);
    const viewer = sign(request, q, signed, key, date, scope);
    if (!timingSafeEqual(viewer.signature, Buffer.from(sig, 'hex'))) return response('403');

    for (const name of Object.keys(headers)) {
      if (!keep.has(name) && !Object.hasOwn(signed, name)) delete headers[name];
    }
    headers.host = [{ key: 'Host', value: origin }];
    signed.host = origin;
    signed['x-amz-cf-id'] = config.requestId;
    const upstream = sign(request, q, signed, key, date, scope);
    request.querystring = upstream.params + '&X-Amz-Signature=' + upstream.signature.toString('hex');
    return request;
  };
}

function secretReader(arn, versionId) {
  const { SecretsManagerClient, GetSecretValueCommand } = require('@aws-sdk/client-secrets-manager');
  const client = new SecretsManagerClient({ region: 'us-east-1' });
  let value;
  return async () => {
    if (!value) {
      const result = await client.send(new GetSecretValueCommand({ SecretId: arn, VersionId: versionId }));
      const next = JSON.parse(result.SecretString);
      if (result.VersionId !== versionId || !parseSecret(next)) {
        throw new Error('Invalid edge signing secret');
      }
      value = next;
    }
    return value;
  };
}

exports.createHandler = createHandler;
exports.normalizeEndpointHost = normalizeEndpointHost;
