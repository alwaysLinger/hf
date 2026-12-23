<?php
declare(strict_types=1);

use Hyperf\Config\Config;
use Hyperf\Config\ProviderConfig;
use Hyperf\Di\Definition\PriorityDefinition;

require $argv[1];

final class ConfigLimitProbe extends ProviderConfig
{
    public static function combine(array ...$configs): array
    {
        return parent::merge(...$configs);
    }
}

$repo = new Config([]);
$repo->set('servers.b.port', 8082);
$repo->set('servers.a.port', 8081);

$mixed = ConfigLimitProbe::combine(
    ['listeners' => ['audit' => 'AuditListener']],
    ['listeners' => ['LogListener']]
);

$base = new PriorityDefinition('Local', 1);
ConfigLimitProbe::combine(
    ['dependencies' => ['Cache' => $base]],
    ['dependencies' => ['Cache' => new PriorityDefinition('Shared', 10)]]
);

echo json_encode([
    ['case' => 'config_map_wildcard_order', 'value' => $repo->get('servers.*.port')],
    ['case' => 'provider_mixed_array', 'value' => $mixed['listeners']],
    ['case' => 'provider_priority_input_after_merge', 'value' => $base->getDefinition()],
], JSON_THROW_ON_ERROR), PHP_EOL;
