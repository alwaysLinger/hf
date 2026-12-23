<?php
declare(strict_types=1);

use Hyperf\Config\Config;

require $argv[1];

$repo = new Config([
    'client' => ['request' => ['timeout' => 10, 'verify' => false, 'token' => null]],
    'client.request.timeout' => 999,
    'literal.key' => 'only',
    'servers' => [['port' => 80], ['port' => 443], ['host' => 'local']],
    'zones' => [['ids' => [2, 5]], ['ids' => [9]], []],
    'mode' => 'legacy',
    '' => 'empty',
]);

$rows = [];
$emit = static function (string $case, mixed $value) use (&$rows): void {
    $rows[] = compact('case', 'value');
};
$emit('config_nested_over_literal', $repo->get('client.request.timeout', -1));
$emit('config_literal_has', $repo->has('literal.key'));
$emit('config_literal_get', $repo->get('literal.key', 'fallback'));
$emit('config_null_has', $repo->has('client.request.token'));
$emit('config_null_get', $repo->get('client.request.token', 'fallback'));
$emit('config_null_child_missing', $repo->get('client.request.token.id', 'absent'));
$emit('config_missing_has', $repo->has('client.request.unknown'));
$emit('config_false_get', $repo->get('client.request.verify', true));
$emit('config_lazy_default', $repo->get('unknown', static fn () => $repo->get('mode')));
$emit('config_empty_key', $repo->get('', null));
$emit('config_list_index', $repo->get('servers.1.port'));
$emit('config_list_index_padded', $repo->has('servers.01.port'));
$emit('config_wildcard_has', $repo->has('servers.*.port'));
$emit('config_wildcard_get', $repo->get('servers.*.port', -1));
$emit('config_double_wildcard', $repo->get('zones.*.ids.*'));
$emit('config_wildcard_scalar', $repo->get('mode.*', 'missing'));

$repo->set('client.request.timeout', 0);
$emit('config_overwrite_siblings', $repo->get('client.request'));
$repo->set('literal.key', 'created');
$emit('config_literal_write', $repo->get('literal'));
$repo->set('mode.active', true);
$emit('config_replace_scalar', $repo->get('mode'));
$repo->set('client.request.token.id', null);
$emit('config_replace_null', $repo->get('client.request.token'));
$repo->set('client..name', 'client-a');
$emit('config_empty_segment', $repo->get('client..name'));
$repo->set('servers.3.port', 22);
$emit('config_list_append', $repo->get('servers.*.port'));
$repo->set('servers.*.tls', ['enabled' => true]);
$repo->set('servers.0.tls.enabled', false);
$emit('config_wildcard_write', $repo->get('servers.*.tls.enabled'));
$repo->set('servers.7.port', 8080);
$emit('config_sparse_gap', $repo->has('servers.6'));
$emit('config_sparse_write', $repo->get('servers.7.port'));
$emit('config_sparse_preserve', $repo->get('servers.1.port'));
$repo->set('pool.0.weight', 1);
$repo->set('pool.1.weight', 3);
$emit('config_new_list', $repo->get('pool'));
$repo->set('missing.*.child', 1);
$emit('config_wildcard_no_children', $repo->get('missing'));

echo json_encode($rows, JSON_THROW_ON_ERROR), PHP_EOL;
