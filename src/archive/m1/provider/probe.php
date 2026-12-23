<?php
declare(strict_types=1);

use Hyperf\Config\ProviderConfig;
use Hyperf\Di\Definition\PriorityDefinition as Priority;

require $argv[1];

// Invoke the real protected entry points without Composer discovery or cache.
final class ProbeProviders extends ProviderConfig
{
    public static function run(array $providers): array
    {
        return parent::loadProviders($providers);
    }

    public static function combine(array ...$configs): array
    {
        return parent::merge(...$configs);
    }
}

final class FirstProvider
{
    public static int $calls = 0;

    public function __invoke(): array
    {
        ++self::$calls;
        return [
            'listeners' => ['L1', 'Common'],
            'annotations' => ['scan' => ['paths' => ['src']], 'enabled' => false],
            'hook' => 'first',
            'dependencies' => [
                'Log' => 'A',
                'Store' => 'Plain',
                'Cache' => new Priority('Low', -10),
                'Transport' => new Priority('Early', 1),
                'File' => new Priority('Disk', 6),
            ],
        ];
    }
}

final class SecondProvider
{
    public function __invoke(): array
    {
        return [
            'listeners' => ['Common', 'L2'],
            'annotations' => ['scan' => ['paths' => ['app'], 'ignore' => ['tests']], 'enabled' => true],
            'hook' => ['next', 'last'],
            'dependencies' => [
                'Log' => 'B',
                'Store' => new Priority('Preferred', -5),
                'Cache' => new Priority('High', -2),
                'Transport' => new Priority('Late', 5),
                'File' => new Priority('Disk', 1),
            ],
        ];
    }
}

final class ThirdProvider
{
    public function __invoke(): array
    {
        return [
            'dependencies' => [
                'Store' => 'PlainAgain',
                'Cache' => new Priority('Tied', -2),
                'Transport' => new Priority('Early', 5),
                'File' => new Priority('Memory', 4),
            ],
        ];
    }
}

$rows = [];
$emit = static function (string $case, mixed $value) use (&$rows): void {
    $rows[] = compact('case', 'value');
};
$emit('provider_empty', count(ProbeProviders::run([])));
$emit('provider_skip_invalid', count(ProbeProviders::run([null, 'NoSuchProvider', stdClass::class])));
$merged = ProbeProviders::run([FirstProvider::class, SecondProvider::class, ThirdProvider::class]);
$emit('provider_append', $merged['listeners']);
$emit('provider_recursive', $merged['annotations']);
$emit('provider_scalar_list', $merged['hook']);
$deps = $merged['dependencies'];
$emit('provider_plain_last', $deps['Log']);
$emit('provider_priority_beats_plain', $deps['Store']->getDefinition());
$emit('provider_negative_tie', $deps['Cache']->getDefinition());
$emit('provider_negative_candidates', $deps['Cache']->getDependencies());
$emit('provider_raise_keeps_order', $deps['Transport']->getDefinition());
$emit('provider_raise_candidates', $deps['Transport']->getDependencies());
$emit('provider_lower_ignored', $deps['File']->getDefinition());
$emit('provider_lower_candidates', $deps['File']->getDependencies());
$again = ProbeProviders::run([FirstProvider::class, FirstProvider::class]);
$emit('provider_duplicate_list', $again['listeners']);
$emit('provider_duplicate_calls', FirstProvider::$calls);
$reverse = ProbeProviders::run([SecondProvider::class, FirstProvider::class]);
$emit('provider_order_reversed', $reverse['dependencies']['Log']);
$direct = ProbeProviders::combine(
    ['nested' => ['dependencies' => ['K' => 'first']], 'flag' => null, 'publish' => [['id' => 1]]],
    ['nested' => ['dependencies' => ['K' => 'second']], 'flag' => false, 'publish' => [['id' => 2]]],
    ['flag' => 0]
);
$emit('provider_nested_dependencies', $direct['nested']);
$emit('provider_repeated_scalar', $direct['flag']);
$emit('provider_list_of_maps', $direct['publish']);
$candidates = (new Priority('A'))->merge(new Priority('B', 4));
$multi = ProbeProviders::combine(
    ['dependencies' => ['K' => new Priority('C', -1)]],
    ['dependencies' => ['K' => $candidates]],
    ['dependencies' => ['K' => new Priority('C', 8)]]
);
$emit('provider_merged_candidates', $multi['dependencies']['K']->getDependencies());
$emit('provider_merged_winner', $multi['dependencies']['K']->getDefinition());

echo json_encode($rows, JSON_THROW_ON_ERROR), PHP_EOL;
