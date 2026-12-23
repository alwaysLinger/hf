<?php
declare(strict_types=1);

use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSource;
use Hyperf\Di\Exception\InvalidDefinitionException;
use Psr\Container\ContainerInterface;

require $argv[1];

interface Counter
{
    public function next(): int;
}

final class MemoryCounter implements Counter
{
    private int $number = 0;

    public function next(): int
    {
        return ++$this->number;
    }
}

final class Service
{
    public function __construct(public Counter $counter) {}
}

final class Ticket
{
    public function __construct(public int $serial, public Counter $counter) {}
}

interface Unbound
{
    public function missing(): void;
}

function buildContainer(): Container
{
    $calls = 0;
    return new Container(new DefinitionSource([
        Counter::class => MemoryCounter::class,
        Ticket::class => static function (ContainerInterface $c) use (&$calls): Ticket {
            return new Ticket(++$calls, $c->get(Counter::class));
        },
    ]));
}

// An existing but unbound interface cannot be instantiated. Other errors are fatal.
function missing(callable $lookup): bool
{
    try {
        $lookup();
    } catch (InvalidDefinitionException $e) {
        if (!str_starts_with($e->getMessage(), 'Entry "Unbound" cannot be resolved: the class is not instantiable')) {
            throw $e;
        }
        return true;
    }
    throw new LogicException('The unbound interface unexpectedly resolved');
}

$rows = [];
$add = static function (string $case, mixed $value) use (&$rows): void {
    $rows[] = compact('case', 'value');
};
$c = buildContainer();
$service = $c->get(Service::class);
$counter = $c->get(Counter::class);
$add('di_interface', [$service->counter instanceof MemoryCounter, $service->counter === $counter]);
$add('di_get_shared', $service === $c->get(Service::class));
$first = $c->make(Service::class);
$second = $c->make(Service::class);
$add('di_make_fresh', [$first !== $service, $second !== $first, $second !== $service]);
$add('di_make_keeps_get', $service === $c->get(Service::class));
$add('di_shared_dependency', [$first->counter === $counter, $second->counter === $counter]);
$add('di_dependency_state', [$service->counter->next(), $first->counter->next(), $second->counter->next()]);

$other = buildContainer()->get(Service::class);
$add('di_isolation', [$other !== $service, $other->counter !== $counter, $other->counter->next(), $counter->next()]);

$ticket = $c->get(Ticket::class);
$again = $c->get(Ticket::class);
$fresh = $c->make(Ticket::class);
$add('di_factory_identity', [$ticket === $again, $ticket !== $fresh, $ticket === $c->get(Ticket::class)]);
$add('di_factory_calls', [$ticket->serial, $again->serial, $fresh->serial]);
$add('di_factory_dependency', [$ticket->counter === $counter, $fresh->counter === $counter]);
$add('di_missing_get', missing(static fn () => $c->get(Unbound::class)));
$add('di_missing_make', missing(static fn () => $c->make(Unbound::class)));

echo json_encode($rows, JSON_THROW_ON_ERROR), "\n";
