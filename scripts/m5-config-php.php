<?php
declare(strict_types=1);

// Load only Hyperf's value object and pass the real gateway row through it.
require getenv('HYPERF_PHP_HOME') . '/hyperf/src/config-etcd/src/KV.php';

$row = json_decode(stream_get_contents(STDIN), true, 512, JSON_THROW_ON_ERROR)['kvs'][0];
$row['key'] = base64_decode($row['key'], true);
$row['value'] = base64_decode($row['value'], true);
$kv = new Hyperf\ConfigEtcd\KV($row);
if (!$kv->isValid() || $kv->value !== $row['value'] || $kv->key !== $row['key']
    || $row['create_revision'] === $row['mod_revision'] || $kv->modRevision !== $row['create_revision']) {
    throw new RuntimeException('Unexpected Hyperf etcd mapping, re-evaluate current behavior');
}
echo "Hyperf KV: modRevision equals create_revision on the updated row, differs from gateway mod_revision\n";
