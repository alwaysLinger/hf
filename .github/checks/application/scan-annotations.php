<?php

declare(strict_types=1);

// Static inventory only. Load the locked parser, never include an audited PHP file.
use PhpParser\ConstExprEvaluator;
use PhpParser\Node;
use PhpParser\Node\Expr;
use PhpParser\Node\Stmt;
use PhpParser\NodeFinder;
use PhpParser\NodeTraverser;
use PhpParser\NodeVisitor\NameResolver;
use PhpParser\ParserFactory;
use PhpParser\PrettyPrinter\Standard;

const DECLARATIONS = ['targets', 'repeatable', 'parent', 'constructor', 'parameters', 'collector'];
const ASPECTS = ['annotations', 'classes', 'priority', 'registration'];
const AROUND = 'Hyperf\Di\Aop\AroundInterface';
const ASPECT = 'Hyperf\Di\Annotation\Aspect';
const ANNOTATION = 'Hyperf\Di\Annotation\AnnotationInterface';

function literal(Expr $expr): mixed
{
    // Evaluate literal array keys, class-string concatenations and PHP target flags.
    $eval = new ConstExprEvaluator(static function (Expr $node) {
        if ($node instanceof Expr\ClassConstFetch && $node->class instanceof Node\Name) {
            if ((string) $node->name === 'class') {
                return (string) $node->class;
            }
            if ((string) $node->class === 'Attribute' && $node->name instanceof Node\Identifier) {
                return constant('Attribute::' . $node->name);
            }
        }
        throw new RuntimeException('Review non-literal rule at line ' . $node->getStartLine());
    });
    return $eval->evaluateDirectly($expr);
}

function collect(array &$types, array &$providers, string $path, string $code, string $provider): void
{
    static $parser, $printer;
    $parser ??= (new ParserFactory())->createForNewestSupportedVersion();
    $printer ??= new Standard();
    $nodes = (new NodeTraverser(new NameResolver()))->traverse($parser->parse($code));
    foreach ((new NodeFinder())->findInstanceOf($nodes, Stmt\ClassLike::class) as $class) {
        $isClass = $class instanceof Stmt\Class_;
        if ((!$isClass && !$class instanceof Stmt\Trait_) || $class->name === null) {
            continue;
        }
        $name = (string) $class->namespacedName;
        if (isset($types[$name])) {
            throw new RuntimeException("Duplicate PHP class $name in $path");
        }
        // Keep only the metadata needed to follow inheritance across files.
        $meta = [
            'package' => explode('/', $path)[1],
            'source' => $path . '#L' . $class->name->getStartLine(),
            'digest' => hash('sha256', $code),
            'parent' => $isClass ? (string) $class->extends : '',
            'interfaces' => $isClass ? array_map('strval', $class->implements) : [],
            'abstract' => !$isClass || $class->isAbstract(),
        ];
        foreach ($class->getTraitUses() as $use) {
            foreach ($use->traits as $trait) {
                $meta['traits'][] = (string) $trait;
            }
        }
        foreach ($class->attrGroups as $group) {
            foreach ($group->attrs as $attr) {
                if (in_array((string) $attr->name, ['Attribute', ASPECT], true)) {
                    $meta[(string) $attr->name] = $attr;
                }
            }
        }
        if ($ctor = $class->getMethod('__construct')) {
            $meta['ctor'] = $path . '#L' . $ctor->getStartLine();
            $meta['params'] = implode(', ', array_map(
                static function ($param) use ($printer) {
                    $param->setAttribute('comments', []);
                    return $printer->prettyPrint([$param]);
                }, $ctor->params
            ));
        }
        foreach (['annotations', 'classes', 'priority'] as $field) {
            $prop = $class->getProperty($field);
            if ($prop && $prop->isPublic()) {
                foreach ($prop->props as $property) {
                    if ((string) $property->name === $field) {
                        $meta['defaults'][$field] = $property->default;
                    }
                }
            }
        }
        $types[$name] = $meta;
        if ($name !== $provider) {
            continue;
        }
        foreach ($class->getMethod('__invoke')?->stmts ?? [] as $stmt) {
            if (!$stmt instanceof Stmt\Return_ || !$stmt->expr instanceof Expr\Array_) {
                continue;
            }
            foreach ($stmt->expr->items as $item) {
                if (!$item->key instanceof Node\Scalar\String_ || $item->key->value !== 'aspects') {
                    continue;
                }
                if (!$item->value instanceof Expr\Array_) {
                    throw new RuntimeException("Review dynamic aspect registration in $path");
                }
                foreach ($item->value->items as $rule) {
                    $aspect = literal($rule->key ?? $rule->value);
                    $priority = $rule->key ? literal($rule->value) : null;
                    $providers[$aspect][$path . '#L' . $rule->getStartLine()] = $priority;
                }
            }
        }
    }
}

// PHP resolves a local constructor first, then imported traits, then parents.
function constructor(array $types, string $name, array $visited = []): array
{
    if ($name === '') {
        return ['none', ''];
    }
    if (!isset($types[$name])) {
        return ['external ' . $name, 'unknown'];
    }
    if (isset($visited[$name])) {
        throw new RuntimeException("Circular ancestry at $name");
    }
    $visited[$name] = true;
    $type = $types[$name];
    if (isset($type['ctor'])) {
        return [$type['ctor'], $type['params']];
    }
    foreach ($type['traits'] ?? [] as $trait) {
        $signature = constructor($types, $trait, $visited);
        if ($signature[0] !== 'none') {
            return $signature;
        }
    }
    return constructor($types, $type['parent'], $visited);
}

function describeAttribute(array $types, array $lineage, array $interfaces): array
{
    $type = reset($lineage);
    $attr = $type['Attribute'];
    $flags = isset($attr->args[0]) ? literal($attr->args[0]->value) : Attribute::TARGET_ALL;
    $targets = [];
    foreach (['CLASS', 'METHOD', 'PROPERTY', 'CLASS_CONSTANT', 'PARAMETER', 'FUNCTION'] as $target) {
        if ($flags & constant('Attribute::TARGET_' . $target)) {
            $targets[] = $target;
        }
    }
    [$constructor, $parameters] = constructor($types, array_key_first($lineage));
    return [
        implode('|', $targets),
        ($flags & Attribute::IS_REPEATABLE) ? 'yes' : 'no',
        $type['parent'], $constructor, $parameters,
        in_array(ANNOTATION, $interfaces, true) ? 'AnnotationInterface' : 'other',
    ];
}

function describeAspect(array $lineage, array $registrations): array
{
    $type = reset($lineage);
    $defaults = [];
    foreach ($lineage as $ancestor) {
        $defaults += $ancestor['defaults'] ?? [];
    }
    $defaults = array_map(fn ($expr) => $expr ? literal($expr) : null, $defaults);
    $args = [];
    if (isset($type[ASPECT])) {
        $attr = $type[ASPECT];
        foreach ($attr->args as $index => $arg) {
            $key = $arg->name ? (string) $arg->name : ['classes', 'annotations', 'priority'][$index];
            $args[$key] = literal($arg->value);
        }
        if (isset($args['priority']) && !empty($defaults['priority']) && $args['priority'] !== $defaults['priority']) {
            throw new RuntimeException('Conflicting aspect priorities in ' . $type['source']);
        }
        $registrations[explode('#', $type['source'])[0] . '#L' . $attr->getStartLine()] = $args['priority'] ?? null;
    }
    // Scanner falls back to the public property, then AspectCollector defaults to 0.
    $priority = $args['priority'] ?? (reset($registrations) ?: ($defaults['priority'] ?? 0));
    $rules = fn ($key) => implode('|', array_unique(array_merge($args[$key] ?? [], $defaults[$key] ?? [])));
    return [
        $rules('annotations'), $rules('classes'), $priority,
        $registrations ? implode('|', array_keys($registrations)) : 'unregistered',
    ];
}

function inventory(array $types, array $providers): array
{
    $rows = ['declarations' => [], 'aspects' => []];
    foreach ($types as $name => $type) {
        $lineage = [];
        for ($key = $name; isset($types[$key]); $key = $types[$key]['parent']) {
            if (isset($lineage[$key])) {
                throw new RuntimeException("Circular class ancestry at $key");
            }
            $lineage[$key] = $types[$key];
        }
        $interfaces = array_merge(...array_column($lineage, 'interfaces'));
        // Detect file-level changes even when a class keeps its public signature.
        $base = ['package' => $type['package'], 'name' => $name, 'source' => $type['source'],
            'change' => array_column($lineage, 'digest')];
        if (isset($type['Attribute'])) {
            $attribute = describeAttribute($types, $lineage, $interfaces);
            $rows['declarations'][$name] = $base + array_combine(DECLARATIONS, $attribute);
        }
        if (!$type['abstract'] && in_array(AROUND, $interfaces, true)) {
            $aspect = describeAspect($lineage, $providers[$name] ?? []);
            $rows['aspects'][$name] = $base + array_combine(ASPECTS, $aspect);
        }
    }
    foreach (array_diff_key($providers, $rows['aspects']) as $missing => $_) {
        throw new RuntimeException("Unresolved registered aspect $missing");
    }
    return $rows;
}

function scan(string $root): array
{
    $types = $providers = [];
    foreach (glob("$root/src/*/src", GLOB_ONLYDIR) as $dir) {
        $pkg = json_decode(file_get_contents(dirname($dir) . '/composer.json'), true, flags: JSON_THROW_ON_ERROR);
        $provider = $pkg['extra']['hyperf']['config'] ?? '';
        foreach (new RecursiveIteratorIterator(new RecursiveDirectoryIterator($dir)) as $file) {
            if ($file->getExtension() !== 'php' || !$file->isFile()) {
                continue;
            }
            $path = substr($file->getPathname(), strlen($root) + 1);
            collect($types, $providers, $path, file_get_contents($file->getPathname()), $provider);
        }
    }

    // IDE helper files mirror runtime classes but are not autoloaded declarations.
    $runtime = inventory($types, $providers);
    $helpers = $unused = [];
    $output = "$root/src/ide-helper/output";
    foreach (new RecursiveIteratorIterator(new RecursiveDirectoryIterator($output)) as $file) {
        if ($file->getExtension() === 'php' && $file->isFile()) {
            collect($helpers, $unused, substr($file->getPathname(), strlen($root) + 1), file_get_contents($file->getPathname()), '');
        }
    }
    if (count($helpers) !== 48 || array_diff_key($helpers, $runtime['declarations'])) {
        throw new RuntimeException('Review IDE helper mirrors');
    }
    return $runtime;
}

function table(array $fields, array $tag, array $master): string
{
    $out = fopen('php://memory', 'w+');
    fputcsv($out, ['version', 'package', 'name', 'source', 'change', ...$fields], escape: '');
    $names = array_keys($tag + $master);
    sort($names, SORT_STRING);
    foreach ($names as $name) {
        $a = $tag[$name] ?? null;
        $b = $master[$name] ?? null;
        $change = match (true) {
            $a === $b => 'same',
            !$a => 'added',
            !$b => 'removed',
            default => 'changed',
        };
        $versions = $a === $b ? ['both' => $a] : ['tag' => $a, 'master' => $b];
        foreach (array_filter($versions) as $version => $row) {
            $row['change'] = $change;
            fputcsv($out, [$version, ...$row], escape: '');
        }
    }
    rewind($out);
    return stream_get_contents($out);
}

function saveTable(string $name, string $bytes, bool $write): void
{
    $target = dirname(__DIR__, 3) . "/internal/acceptance/testdata/annotations/$name.csv";
    if ($write && file_put_contents($target, $bytes) !== strlen($bytes)) {
        throw new RuntimeException("Failed to write $target");
    }
    if (file_get_contents($target) !== $bytes) {
        throw new RuntimeException("Review changed $name.csv");
    }
}

function checkScanner(): void
{
    $code = <<<'FIXTURE'
    <?php
    namespace Test;
    use Attribute as Flag;
    // #[Attribute] class Decoy {}
    trait Defaults { public function __construct(int $weight = 2) {} }
    class Base { use Defaults; }
    #[Flag(Flag::TARGET_METHOD | Flag::IS_REPEATABLE)]
    class Mark extends Base {}
    abstract class Layer implements \Hyperf\Di\Aop\AroundInterface {
        public array $annotations = [Mark::class];
    }
    class Manual extends Layer {}
    #[\Hyperf\Di\Annotation\Aspect(priority: 4)]
    class Auto extends Layer {}
    class Shared extends Layer {}
    class ConfigProvider {
        public function __invoke() {
            return ['aspects' => [Shared::class => 12], 'ignored' => [Manual::class]];
        }
    }
    FIXTURE;
    $types = $providers = [];
    collect($types, $providers, 'src/test/src/Mark.php', $code, 'Test\ConfigProvider');
    $rows = inventory($types, $providers);
    $marks = $rows['declarations'];
    $rules = $rows['aspects'];
    if (array_keys($marks) !== ['Test\Mark'] || $marks['Test\Mark']['parameters'] !== 'int $weight = 2'
        || $marks['Test\Mark']['targets'] !== 'METHOD' || $marks['Test\Mark']['repeatable'] !== 'yes'
        || count($rules) !== 3 || $rules['Test\Manual']['registration'] !== 'unregistered'
        || $rules['Test\Auto']['priority'] !== 4 || $rules['Test\Shared']['priority'] !== 12
        || $rules['Test\Shared']['annotations'] !== 'Test\Mark') {
        throw new RuntimeException('Invalid declarations or registrations in scanner control');
    }
    $types = $providers = [];
    $mutation = str_replace('class Mark extends Base {}', 'class Mark extends Base { function value() {} }', $code);
    collect($types, $providers, 'src/test/src/Mark.php', $mutation, 'Test\ConfigProvider');
    $changed = inventory($types, $providers)['declarations'];
    if (substr_count(table(DECLARATIONS, $marks, $changed), ',changed,') !== 2) {
        throw new RuntimeException('Undetected implementation change');
    }
}

require getenv('HYPERF_PHP_HOME') . '/root/vendor/autoload.php';
if (realpath($argv[0]) !== __FILE__) {
    return;
}
if (!in_array($argc, [3, 4], true) || ($argc === 4 && $argv[3] !== '--write')) {
    fwrite(STDERR, "usage: php scan-annotations.php TAG_ROOT MASTER_ROOT [--write]\n");
    exit(2);
}
checkScanner();
$tag = scan(realpath($argv[1]));
$master = scan(realpath($argv[2]));
foreach (['declarations' => DECLARATIONS, 'aspects' => ASPECTS] as $name => $fields) {
    saveTable($name, table($fields, $tag[$name], $master[$name]), $argc === 4);
    printf("%s: tag %d, master %d\n", $name, count($tag[$name]), count($master[$name]));
}
