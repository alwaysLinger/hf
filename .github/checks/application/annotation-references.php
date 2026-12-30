<?php
declare(strict_types=1);

// Resolve aliases in the syntax tree. Never load a class from either input tree.
use PhpParser\Node;
use PhpParser\NodeFinder;
use PhpParser\NodeTraverser;
use PhpParser\NodeVisitor\NameResolver;
use PhpParser\ParserFactory;

require getenv('HYPERF_PHP_HOME') . '/root/vendor/autoload.php';

$parser = (new ParserFactory())->createForNewestSupportedVersion();
$finder = new NodeFinder();
$root = realpath($argv[1]);
$declared = $links = [];

foreach (glob($root . '/src/*/src', GLOB_ONLYDIR) as $dir) {
    $package = basename(dirname($dir));
    foreach (new RecursiveIteratorIterator(new RecursiveDirectoryIterator($dir)) as $file) {
        if ($file->getExtension() !== 'php') {
            continue;
        }
        $path = substr($file->getPathname(), strlen($root) + 1);
        $tree = (new NodeTraverser(new NameResolver()))->traverse($parser->parse(file_get_contents($file->getPathname())));
        foreach ($finder->findInstanceOf($tree, Node\Stmt\Class_::class) as $class) {
            foreach ($class->attrGroups as $group) {
                foreach ($group->attrs as $attribute) {
                    if ($attribute->name->toString() === 'Attribute') {
                        $declared[$class->namespacedName->toString()] = $package;
                    }
                }
            }
        }
        foreach ($finder->find($tree, static fn(Node $n) => $n instanceof Node\Attribute
            || $n instanceof Node\Expr\ClassConstFetch || $n instanceof Node\Expr\New_
            || $n instanceof Node\Expr\Instanceof_ || $n instanceof Node\Expr\StaticCall
            || $n instanceof Node\ArrayItem) as $node) {
            $source = $path . '#L' . $node->getStartLine();
            if ($node instanceof Node\ArrayItem) {
                if ($file->getFilename() === 'ConfigProvider.php' && $node->key instanceof Node\Scalar\String_
                    && in_array($node->key->value, ['annotations', 'aspects', 'collectors'], true)) {
                    $links[] = [$package, 'provider', $node->key->value, $source];
                }
                continue;
            }
            $name = $node instanceof Node\Attribute ? $node->name : $node->class;
            if (!$name instanceof Node\Name) {
                continue;
            }
            $symbol = $name->toString();
            if ($node instanceof Node\Expr\StaticCall && $node->name instanceof Node\Identifier
                && preg_match('/\\\\(AnnotationCollector|AspectCollector|EventAnnotationCollector|ListenerCollector|CacheListenerCollector|ConstantsCollector|EnumCollector|CommandCollector|ValidationCollector|SocketIORouter)$/D', $symbol)) {
                $links[] = [$package, 'collector', $symbol . '::' . $node->name, $source];
            } else {
                $links[] = [$package, $node->getType(), $symbol, $source];
            }
        }
    }
}
$sites = [];
foreach ($links as [$package, $kind, $symbol, $source]) {
    if (isset($declared[$symbol])) {
        // Class constants and type checks are references, not proof of execution.
        $kind = $kind === 'Attribute' ? 'attribute' : 'reference';
    } elseif (!in_array($kind, ['provider', 'collector'], true)) {
        continue;
    }
    $sites[implode('|', [$package, $kind, $symbol, $source])] =
        [$package, $kind, $declared[$symbol] ?? '-', $symbol, $source];
}
ksort($sites);
foreach ($sites as $row) {
    echo json_encode($row, JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES), "\n";
}
