<?php
declare(strict_types=1);

use Hyperf\Event\EventDispatcher;
use Hyperf\Event\ListenerProvider;

require $argv[1];

interface Auditable {}
abstract class OrderEvent {}
final class OrderPaid extends OrderEvent implements Auditable {}
final class OrderRefunded extends OrderEvent implements Auditable {}
final class OrderDraft extends OrderEvent {}
final class InventoryChecked implements Auditable {}
final class UserCreated {}
final class UserDeleted {}

$trace = [];
$record = static function (string $label) use (&$trace): Closure {
    return static function (object $event) use (&$trace, $label): void {
        $trace[] = $label;
    };
};
$rows = [];
$observe = static function (string $case, ListenerProvider $provider, object $event) use (&$rows, &$trace): void {
    $trace = [];
    (new EventDispatcher($provider))->dispatch($event);
    $rows[] = ['case' => $case, 'value' => $trace];
};

$p = new ListenerProvider();
$p->on(Auditable::class, $record('audit'), 30);
$p->on(OrderEvent::class, $record('update_order'), 20);
$p->on(OrderPaid::class, $record('send_receipt'), 10);
$observe('polymorph_order_paid', $p, new OrderPaid());
$observe('polymorph_order_refunded', $p, new OrderRefunded());
$observe('polymorph_parent_only', $p, new OrderDraft());
$observe('polymorph_interface_only', $p, new InventoryChecked());
$observe('polymorph_unrelated', $p, new UserDeleted());
$p->on(UserCreated::class, $record('welcome'));
$observe('polymorph_exact_fallback', $p, new UserCreated());

$p = new ListenerProvider();
$p->on(OrderEvent::class, $record('parent_first'));
$p->on(OrderPaid::class, $record('specific'));
$p->on(Auditable::class, $record('interface'));
$p->on(OrderEvent::class, $record('parent_last'));
$p->on(OrderPaid::class, $record('priority'), 2);
$observe('polymorph_interleaved', $p, new OrderPaid());

$p = new ListenerProvider();
$repeat = $record('repeat');
$p->on(Auditable::class, $repeat);
$p->on(OrderPaid::class, $repeat);
$p->on(Auditable::class, $repeat);
$observe('polymorph_duplicate', $p, new OrderPaid());

$p = new ListenerProvider();
$p->on(OrderEvent::class, $record('base'));
(new EventDispatcher($p))->dispatch(new OrderPaid());
$p->on(Auditable::class, $record('late'), 5);
$observe('polymorph_late_cached', $p, new OrderPaid());
$observe('polymorph_late_new_child', $p, new OrderRefunded());

$p = new ListenerProvider();
(new EventDispatcher($p))->dispatch(new OrderDraft());
$p->on(OrderEvent::class, $record('late_parent'));
$observe('polymorph_late_empty', $p, new OrderDraft());
$observe('polymorph_late_sibling', $p, new OrderPaid());

echo json_encode($rows, JSON_THROW_ON_ERROR), "\n";
