<?php
declare(strict_types=1);

use Hyperf\Contract\PackerInterface;

/** Optional cache profile. Keep object/list shape without rewriting stored bytes. */
final class ObjectJsonPacker implements PackerInterface
{
    public function pack($data): string
    {
        return json_encode($data, JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR);
    }

    public function unpack(string $data): mixed
    {
        return json_decode($data, false, 512, JSON_THROW_ON_ERROR);
    }
}
