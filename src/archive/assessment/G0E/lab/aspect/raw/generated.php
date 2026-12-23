<?php

declare (strict_types=1);
namespace LocalAspectProbe;

class Target
{
    use \Hyperf\Di\Aop\PropertyHandlerTrait;
    function __construct()
    {
        $this->__handlePropertyHandler(__CLASS__);
    }
    use \Hyperf\Di\Aop\ProxyTrait;
    public array $trace = [];
    public function outer(?\RuntimeException $error): string
    {
        $this->trace[] = 'outer';
        return $this->step($error);
    }
    public function step(?\RuntimeException $error): string
    {
        $__function__ = __FUNCTION__;
        $__method__ = __METHOD__;
        return self::__proxyCall(__CLASS__, __FUNCTION__, ['order' => ['error'], 'keys' => compact(['error']), 'variadic' => ''], function (?\RuntimeException $error) use ($__function__, $__method__) {
            $this->trace[] = 'body';
            if ($error !== null) {
                throw $error;
            }
            return 'ok';
        });
    }
}