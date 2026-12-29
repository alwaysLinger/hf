<?php
declare(strict_types=1);

use Hyperf\Database\Model\Model;

require getenv('HYPERF_PHP_HOME') . '/root/vendor/autoload.php';

final class TrackedEntry extends Model
{
    public bool $timestamps = false;
    protected array $casts = ['parent_id' => 'integer', 'attr' => 'array'];
}

$input = json_decode(stream_get_contents(STDIN), true, flags: JSON_THROW_ON_ERROR);
$model = new TrackedEntry();
$out = [];
foreach ($input['Steps'] as $step) {
    match ($step['Op']) {
        'track' => $model->setRawAttributes($input['Rows'][$step['Row']], true),
        'replace' => $model->setRawAttributes($input['Rows'][$step['Row']]),
        'snapshot' => $model->syncChanges($step['Columns']),
        'partial' => $model->syncOriginalAttributes($step['Columns']),
        'baseline' => $model->syncOriginal(),
        'discard' => $model->discardChanges(),
    };
    $flags = [];
    foreach ($input['Queries'] as $columns) {
        $flags[] = [$model->isDirty(...$columns), $model->isClean(...$columns), $model->wasChanged(...$columns)];
    }
    $out[] = [
        'Original' => $model->getRawOriginal(),
        'Current' => $model->getAttributes(),
        'Dirty' => (object) $model->getDirty(),
        'Changes' => (object) $model->getChanges(),
        'Flags' => $flags,
    ];
}
echo json_encode($out, JSON_THROW_ON_ERROR);
