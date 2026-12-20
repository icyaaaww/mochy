function handler(event) {
  if (event.response) {
    // Signed URLs carry authorization, so browsers need no credentialed CORS access.
    event.response.headers['access-control-allow-origin'] = { value: '*' };
    event.response.headers['cache-control'] = { value: 'private, no-store' };
    event.response.headers['referrer-policy'] = { value: 'no-referrer' };
    event.response.headers['content-security-policy'] = { value: 'sandbox' };
    event.response.headers['x-content-type-options'] = { value: 'nosniff' };
    return event.response;
  }
  var request = event.request;
  var headers = request.headers || {};
  if (request.uri === '/model') {
    if (request.method === 'OPTIONS') return {
      statusCode: 204,
      statusDescription: 'No Content',
      headers: {
        'access-control-allow-origin': { value: '*' },
        'access-control-allow-methods': { value: 'GET, HEAD, OPTIONS' },
        'access-control-allow-headers': { value: 'Range, If-Range, If-None-Match, If-Modified-Since' },
        'access-control-max-age': { value: '600' },
        'cache-control': { value: 'no-store' },
      },
    };
    if (request.method !== 'GET' && request.method !== 'HEAD') return {
      statusCode: 405,
      headers: { allow: { value: 'GET, HEAD, OPTIONS' }, 'cache-control': { value: 'no-store' } },
    };
    var qs = request.querystring || {};
    var qk = Object.keys(qs);
    if (qk.length !== 1 || qk[0] !== 'token' || !qs.token || !qs.token.value || qs.token.multiValue) {
      return { statusCode: 403, headers: { 'cache-control': { value: 'no-store' } } };
    }
    var modelKeep = {
      'accept-encoding': true,
      'cdn-loop': true,
      'content-length': true,
      'host': true,
      'origin': true,
      'if-modified-since': true,
      'if-none-match': true,
      'if-range': true,
      'if-unmodified-since': true,
      'range': true,
      'transfer-encoding': true,
      'via': true,
    };
    Object.keys(headers).forEach(function (name) {
      if (!modelKeep[name]) delete headers[name];
    });
    return request;
  }
  if (!request.uri.startsWith(BUCKET_PREFIX) || request.uri === BUCKET_PREFIX) return { statusCode: 404 };
  if (request.method === 'OPTIONS') return {
    statusCode: 204,
    statusDescription: 'No Content',
    headers: {
      'access-control-allow-origin': { value: '*' },
      'access-control-allow-methods': { value: 'GET, HEAD, PUT, OPTIONS' },
      'access-control-allow-headers': { value: 'Content-Type, Content-Length, x-amz-checksum-sha256, x-amz-meta-sha256, Range, If-Range, If-None-Match, If-Modified-Since' },
      'access-control-max-age': { value: '600' },
      'cache-control': { value: 'no-store' },
    },
  };
  if (request.method !== 'GET' && request.method !== 'HEAD' && request.method !== 'PUT') return {
    statusCode: 405,
    headers: { allow: { value: 'GET, HEAD, PUT, OPTIONS' }, 'cache-control': { value: 'no-store' } },
  };
  var keep = {
    'accept-encoding': true,
    'cdn-loop': true,
    'content-length': true,
    'content-type': true,
    'host': true,
    'origin': true,
    'if-modified-since': true,
    'if-none-match': true,
    'if-range': true,
    'if-unmodified-since': true,
    'range': true,
    'transfer-encoding': true,
    'via': true,
    'x-amz-checksum-sha256': true,
    'x-amz-meta-sha256': true,
  };
  Object.keys(headers).forEach(function (name) {
    if (!keep[name]) delete headers[name];
  });
  return request;
}
