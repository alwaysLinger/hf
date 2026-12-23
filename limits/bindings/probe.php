<?php

declare(strict_types=1);

use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSource;
use Hyperf\Event\EventDispatcher;
use Hyperf\Event\ListenerProvider;

require $argv[1];

final class InvoiceStore {}

final class InvoiceService
{
    public function __construct(public InvoiceStore $store) {}
}

final class ReceiptPrinter {}

interface Auditable {}
abstract class OrderEvent {}
final class OrderPaid extends OrderEvent implements Auditable {}

$rows = [];
$add = static function (string $case, mixed $value) use (&$rows): void {
    $rows[] = compact('case', 'value');
};

// Only the store has a registration. The concrete service depends on it.
$invoices = new Container(new DefinitionSource([
    InvoiceStore::class => InvoiceStore::class,
]));
$service = $invoices->get(InvoiceService::class);
$add('di_unregistered_invoice_service', $service instanceof InvoiceService
    && $service->store === $invoices->get(InvoiceStore::class));

$calls = 0;
$printing = new Container(new DefinitionSource([
    ReceiptPrinter::class => static function () use (&$calls): ReceiptPrinter {
        ++$calls;
        return new ReceiptPrinter();
    },
]));
$add('di_printer_factory_calls_before_get', $calls);
$first = $printing->get(ReceiptPrinter::class);
if (!$first instanceof ReceiptPrinter || $first !== $printing->get(ReceiptPrinter::class) || $calls !== 1) {
    throw new LogicException('Expected one shared printer after two lookups');
}

$trace = [];
$record = static function (string $name) use (&$trace): Closure {
    return static function (object $event) use (&$trace, $name): void {
        $trace[] = $name;
    };
};
$listeners = new ListenerProvider();
$listeners->on(Auditable::class, $record('audit'), 30);
$listeners->on(OrderEvent::class, $record('update_order'), 20);
$listeners->on(OrderPaid::class, $record('send_receipt'), 10);
(new EventDispatcher($listeners))->dispatch(new OrderPaid());
$add('event_order_paid_listeners', $trace);

echo json_encode($rows, JSON_THROW_ON_ERROR), PHP_EOL;
